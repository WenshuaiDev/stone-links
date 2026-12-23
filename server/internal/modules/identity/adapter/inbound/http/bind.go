package http

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	kh "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"
	"stone-links/server/internal/middleware"
)

var scopeCode = regexp.MustCompile("^[a-z][a-z0-9_]{0,31}([.][a-z][a-z0-9_]{0,31})+$")
var instant = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}([.][0-9]{1,6})?Z$`)

func timestamp(value string) (time.Time, bool) {
	if !instant.MatchString(value) {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, value)
	return t, err == nil && t.Year() > 0
}
func budget(r *http.Request) int64 {
	if limit := middleware.ModuleLimit(r); limit > 0 {
		return limit
	}
	action := middleware.Action(r.Context())
	for _, policy := range registry {
		if policy.Action == action {
			return policy.Limit
		}
	}
	return defaultLimit
}

func validID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}
func validType(value string) bool {
	mt, p, err := mime.ParseMediaType(value)
	if err != nil || mt != media {
		return false
	}
	for k, v := range p {
		if k != "charset" || !strings.EqualFold(v, "utf-8") {
			return false
		}
	}
	return true
}
func accept(values []string) bool {
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			typ, p, err := mime.ParseMediaType(part)
			if err != nil || typ != media {
				continue
			}
			if q, exists := p["q"]; exists {
				n, e := strconv.ParseFloat(q, 64)
				if e != nil || !(n > 0 && n <= 1) {
					continue
				}
			}
			if cs, exists := p["charset"]; !exists || strings.EqualFold(cs, "utf-8") {
				return true
			}
		}
	}
	return false
}
func preflight(r *http.Request) error {
	if strings.Contains(r.URL.EscapedPath(), "%") || strings.Contains(r.URL.Path, "//") || strings.Contains(r.URL.Path, "/./") || strings.Contains(r.URL.Path, "/../") {
		return invalid("id")
	}
	if r.Method == "OPTIONS" {
		return fail("CSRF_REJECTED")
	}
	if !accept(r.Header.Values("Accept")) {
		return fail("NOT_ACCEPTABLE")
	}
	if r.Method == "GET" {
		var one [1]byte
		if n, err := io.ReadFull(r.Body, one[:]); n != 0 || err != io.EOF {
			return invalid("")
		}
	} else {
		if len(r.Header.Values("Content-Type")) != 1 || !validType(r.Header.Get("Content-Type")) {
			return fail("UNSUPPORTED_MEDIA_TYPE")
		}
		if len(r.Header.Values("Content-Encoding")) != 0 {
			return fail("UNSUPPORTED_MEDIA_TYPE")
		}
		if r.ContentLength > budget(r) {
			return fail("PAYLOAD_TOO_LARGE")
		}
	}
	if (r.URL.RawQuery != "" || r.URL.ForceQuery) && r.Method != "GET" {
		return invalid("")
	}
	return nil
}
func decimal(s string, limit int64) (int64, bool) {
	if s == "" || s[0] < '1' || s[0] > '9' {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n <= limit
}

// The protobuf decoder also accepts aliases, null, numeric enum values and
// quoted numbers. Check the exact wire shape first, without decoding into a
// map (which would silently lose repeated object keys).
func validateObject(data []byte, desc protoreflect.MessageDescriptor) error {
	if !utf8.Valid(data) {
		return invalid("")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := object(d, desc, ""); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return invalid("")
	}
	return nil
}
func object(d *json.Decoder, desc protoreflect.MessageDescriptor, path string) error {
	if first, err := d.Token(); err != nil || first != json.Delim('{') {
		return invalid(path)
	}
	fields := desc.Fields()
	seen := map[string]bool{}
	choices := map[protoreflect.Name]bool{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if !ok || err != nil {
			return invalid(path)
		}
		field := fields.ByJSONName(name)
		if field == nil {
			return invalid(path)
		}
		p := path + name
		if seen[name] {
			return invalid(p)
		}
		seen[name] = true
		if one := field.ContainingOneof(); one != nil && !one.IsSynthetic() {
			if choices[one.Name()] {
				return invalid(p)
			}
			choices[one.Name()] = true
		}
		if !field.IsList() {
			if err := value(d, field, p); err != nil {
				return err
			}
			continue
		}
		if tok, err := d.Token(); err != nil || tok != json.Delim('[') {
			return invalid(p)
		}
		for i := 0; d.More(); i++ {
			if err := value(d, field, fmt.Sprintf("%s[%d]", p, i)); err != nil {
				return err
			}
		}
		if tok, err := d.Token(); err != nil || tok != json.Delim(']') {
			return invalid(p)
		}
	}
	if last, err := d.Token(); err != nil || last != json.Delim('}') {
		return invalid(path)
	}
	for i := 0; i < fields.Len(); i++ {
		f := fields.Get(i)
		if f.HasOptionalKeyword() || seen[f.JSONName()] {
			continue
		}
		if one := f.ContainingOneof(); one != nil && choices[one.Name()] {
			continue
		}
		if desc.Name() == "InspectAccessRequest" && f.Name() == "context" {
			continue
		}
		return invalid(path + f.JSONName())
	}
	return nil
}
func value(d *json.Decoder, f protoreflect.FieldDescriptor, path string) error {
	if f.Kind() == protoreflect.MessageKind && f.Message().FullName() != "google.protobuf.Timestamp" {
		return object(d, f.Message(), path+".")
	}
	tok, err := d.Token()
	if err != nil {
		return invalid(path)
	}
	str, isString := tok.(string)
	switch f.Kind() {
	case protoreflect.MessageKind:
		if _, ok := timestamp(str); !ok {
			return invalid(path)
		}
	case protoreflect.StringKind:
		if !isString || strings.IndexFunc(str, unicode.IsControl) >= 0 {
			return invalid(path)
		}
		if (f.Name() == "role_id" || f.Name() == "id" && f.ContainingMessage().Name() != "SubjectRef" && f.ContainingMessage().Name() != "TargetRef") && !validID(str) {
			return invalid(path)
		}
		if f.Name() == "preview_token" && str == "" {
			return invalid(path)
		}
	case protoreflect.Int64Kind:
		if _, ok := decimal(str, 1<<63-1); !ok {
			return invalid(path)
		}
	case protoreflect.Int32Kind:
		n, ok := tok.(json.Number)
		if !ok {
			return invalid(path)
		}
		if _, ok := decimal(n.String(), 1<<31-1); !ok {
			return invalid(path)
		}
	case protoreflect.BoolKind:
		if _, ok := tok.(bool); !ok {
			return invalid(path)
		}
	case protoreflect.EnumKind:
		e := f.Enum().Values().ByName(protoreflect.Name(str))
		if e == nil || e.Number() == 0 {
			return invalid(path)
		}
	default:
		return invalid(path)
	}
	return nil
}
func decodeBody(r *http.Request, v any) error { return decodeBodyLimit(r, v, budget(r)) }
func decodeBodyLimit(r *http.Request, v any, limit int64) error {
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if int64(len(data)) > limit {
		return fail("PAYLOAD_TOO_LARGE")
	}
	if err != nil {
		return invalid("")
	}
	dst := reflect.ValueOf(v).Elem()
	if dst.Kind() == reflect.Pointer {
		dst.Set(reflect.New(dst.Type().Elem()))
		v = dst.Interface()
	}
	msg, ok := v.(proto.Message)
	if !ok {
		return invalid("")
	}
	if err := validateObject(data, msg.ProtoReflect().Descriptor()); err != nil {
		return err
	}
	if err := protojson.Unmarshal(data, msg); err != nil {
		return invalid("")
	}
	return nil
}
func decodePath(r *http.Request, v any) error {
	if err := kh.DefaultRequestVars(r, v); err != nil {
		return invalid("id")
	}
	if req, ok := v.(interface{ GetCode() string }); ok {
		if len(req.GetCode()) > 128 || !scopeCode.MatchString(req.GetCode()) {
			return invalid("code")
		}
		return nil
	}
	if req, ok := v.(interface{ GetId() string }); !ok || !validID(req.GetId()) {
		return invalid("id")
	}
	return nil
}
func queryValue(f protoreflect.FieldDescriptor, s string) (protoreflect.Value, bool) {
	switch f.Kind() {
	case protoreflect.Int32Kind:
		limit := int64(1<<31 - 1)
		switch f.Name() {
		case "page":
			limit = 1000000
		case "page_size":
			limit = 100
		}
		n, ok := decimal(s, limit)
		return protoreflect.ValueOfInt32(int32(n)), ok
	case protoreflect.BoolKind:
		return protoreflect.ValueOfBool(s == "true"), s == "true" || s == "false"
	case protoreflect.EnumKind:
		e := f.Enum().Values().ByName(protoreflect.Name(s))
		if e != nil && e.Number() != 0 {
			return protoreflect.ValueOfEnum(e.Number()), true
		}
	case protoreflect.StringKind:
		switch f.Name() {
		case "keyword":
			s = strings.TrimSpace(s)
			if utf8.RuneCountInString(s) > 64 {
				return protoreflect.Value{}, false
			}
		case "role_id", "batch_id", "client_request_id", "operation_id", "item_id":
			if !validID(s) {
				return protoreflect.Value{}, false
			}
		default:
			if s == "" || utf8.RuneCountInString(s) > 128 {
				return protoreflect.Value{}, false
			}
		}
		return protoreflect.ValueOfString(s), true
	case protoreflect.MessageKind:
		if t, ok := timestamp(s); ok && f.Message().FullName() == "google.protobuf.Timestamp" {
			return protoreflect.ValueOfMessage(timestamppb.New(t).ProtoReflect()), true
		}
	}
	return protoreflect.Value{}, false
}
func decodeQuery(r *http.Request, v any) error {
	if r.Method != "GET" {
		return nil
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || r.URL.ForceQuery {
		return invalid("")
	}
	msg := v.(proto.Message).ProtoReflect()
	fields := msg.Descriptor().Fields()
	for k, items := range q {
		f := fields.ByJSONName(k)
		if len(items) != 1 || !utf8.ValidString(items[0]) || strings.IndexFunc(items[0], unicode.IsControl) >= 0 || f == nil || k == "id" || k == "code" {
			return invalid("")
		}
		value, ok := queryValue(f, items[0])
		if !ok {
			return invalid(k)
		}
		msg.Set(f, value)
	}
	for i := 0; i < fields.Len(); i++ {
		f := fields.Get(i)
		if f.Name() != "id" && f.Name() != "code" && !f.HasOptionalKeyword() && !q.Has(f.JSONName()) {
			return invalid(f.JSONName())
		}
	}
	return nil
}

// DecodeModuleRequestLimit applies the registered wire budget and identifier
// convention. Modules that use opaque application identifiers opt out.
func DecodeModuleRequestLimit(r *http.Request, input proto.Message, limit int64, requireUUID bool) error {
	if limit <= 0 {
		return fail("INTERNAL")
	}
	var err error
	if r.Method == "GET" {
		err = decodeQuery(r, input)
	} else {
		err = decodeBodyLimit(r, input, limit)
	}
	if err != nil || !requireUUID {
		return err
	}
	return moduleIdentifiers(input.ProtoReflect(), "")
}

func moduleIdentifiers(msg protoreflect.Message, path string) error {
	fields := msg.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		f := fields.Get(i)
		if f.IsMap() || f.HasPresence() && !msg.Has(f) {
			continue
		}
		name := string(f.Name())
		if f.Kind() != protoreflect.MessageKind && !(f.Kind() == protoreflect.StringKind && (strings.HasSuffix(name, "_id") || strings.HasSuffix(name, "_ids"))) {
			continue
		}
		check := func(v protoreflect.Value, key string) error {
			if f.Kind() == protoreflect.MessageKind {
				return moduleIdentifiers(v.Message(), key+".")
			}
			if !validID(v.String()) {
				return invalid(key)
			}
			return nil
		}
		key := path + f.JSONName()
		if f.IsList() {
			items := msg.Get(f).List()
			for j := 0; j < items.Len(); j++ {
				if e := check(items.Get(j), fmt.Sprintf("%s[%d]", key, j)); e != nil {
					return e
				}
			}
		} else if e := check(msg.Get(f), key); e != nil {
			return e
		}
	}
	return nil
}
func WriteModuleResponse(w http.ResponseWriter, r *http.Request, reply proto.Message, err error) {
	if err != nil {
		encodeError(w, r, err)
		return
	}
	if err = encode(w, r, reply); err != nil {
		encodeError(w, r, err)
	}
}
