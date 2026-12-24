package acquisition

import (
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"

	pb "stone-links/server/gen/device/v1"
)

var metricKey = regexp.MustCompile("^[a-z][a-z0-9_]{0,63}$")
var channelCode = regexp.MustCompile("^[A-Z0-9][A-Z0-9._-]{0,63}$")
var decimal = regexp.MustCompile(`^-?[0-9]+(\.[0-9]{1,6})?$`)
var forbiddenParameter = regexp.MustCompile(`(?i)password|passwd|secret|token|script|payload|address|register|口令|密码|报文|地址|脚本|[;{}<>]`)

func key(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= 'A' && c <= 'Z' {
			return c + 32
		}
		return c
	}, strings.TrimSpace(s))
}
func number(s string, integer bool) *big.Rat {
	if len(s) > 64 || !decimal.MatchString(s) || integer && strings.Contains(s, ".") || len(strings.TrimLeft(strings.Replace(s, ".", "", 1), "-0")) > 15 {
		return nil
	}
	x, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil
	}
	return x
}
func bounds(lo, hi, value *string, integer bool) bool {
	var l, h *big.Rat
	if lo != nil {
		l = number(*lo, integer)
		if l == nil {
			return false
		}
	}
	if hi != nil {
		h = number(*hi, integer)
		if h == nil || l != nil && l.Cmp(h) > 0 {
			return false
		}
	}
	if value == nil {
		return true
	}
	v := number(*value, integer)
	return v != nil && (l == nil || v.Cmp(l) >= 0) && (h == nil || v.Cmp(h) <= 0)
}
func parameter(p *pb.ParameterDefinition, v string) bool {
	switch p.Kind {
	case "NUMBER":
		return bounds(p.Lower, p.Upper, &v, false)
	case "BOOLEAN":
		return has(v, "true", "false")
	case "ENUM":
		return slices.Contains(p.Options, v)
	}
	return false
}
func parameters(ps []*pb.ParameterDefinition) error {
	if len(ps) > 16 {
		return invalid("parameters")
	}
	seen := map[string]bool{}
	for i, p := range ps {
		p.Key = key(p.Key)
		field := fmt.Sprintf("parameters[%d]", i)
		if !metricKey.MatchString(p.Key) || seen[p.Key] || !single(p.Name, 80, true) || forbiddenParameter.MatchString(p.Key+" "+p.Name+" "+p.GetUnit()) {
			return invalid(field + ".key")
		}
		seen[p.Key] = true
		if p.Kind == "NUMBER" {
			if !bounds(p.Lower, p.Upper, p.DefaultValue, false) || len(p.Options) > 0 || !single(p.GetUnit(), 24, false) {
				return invalid(field + ".range")
			}
		} else {
			if !has(p.Kind, "BOOLEAN", "ENUM") || p.Unit != nil || p.Lower != nil || p.Upper != nil || p.Kind == "ENUM" && (len(p.Options) == 0 || len(p.Options) > 32) || p.Kind == "BOOLEAN" && len(p.Options) > 0 {
				return invalid(field + ".kind")
			}
			for j, s := range p.Options {
				if !single(s, 64, true) || forbiddenParameter.MatchString(s) || slices.Contains(p.Options[:j], s) {
					return invalid(field + ".options")
				}
			}
		}
		if p.DefaultValue != nil && !parameter(p, *p.DefaultValue) {
			return invalid(field + ".defaultValue")
		}
	}
	return nil
}
func actual(m *pb.AcquisitionMode, values []*pb.ParameterSetting) error {
	seen := map[string]bool{}
	for _, v := range values {
		v.Key = key(v.Key)
		if seen[v.Key] || !slices.ContainsFunc(m.Parameters, func(p *pb.ParameterDefinition) bool { return p.Key == v.Key && parameter(p, v.Value) }) {
			return invalid("parameters." + v.Key)
		}
		seen[v.Key] = true
	}
	for _, p := range m.Parameters {
		if p.GetRequired() && !seen[p.Key] {
			return invalid("parameters." + p.Key)
		}
	}
	return nil
}
func modeOf(modes []*pb.AcquisitionMode, k string) *pb.AcquisitionMode {
	for _, m := range modes {
		if m.Key == k {
			return m
		}
	}
	return nil
}
func outputAllowed(m *pb.AcquisitionMode, id, nature string) bool {
	return slices.ContainsFunc(m.GetMetrics(), func(x *pb.CapabilityMetric) bool { return x.StandardId == id && x.Nature == nature })
}

type definitions struct {
	standards map[string]*pb.MetricStandard
	refs      map[string]int64
	retained  map[string]int64
}

func (z definitions) reference(id string) (int64, error) {
	s := z.standards[id]
	if s == nil {
		return 0, invalid("standardId")
	}
	version := s.Version
	if !s.Enabled {
		version = z.retained[id]
		if version == 0 {
			return 0, conflict("STANDARD_DISABLED", "standardId")
		}
	}
	z.refs[id] = version
	return version, nil
}

// An omitted purpose occupies the default use of a standard at a position.
// A second use needs its own purpose as well as its own metric key.
type metricUse struct{ channel, standard, purpose string }

func useOf(channel, standard, purpose string) metricUse {
	return metricUse{channel, standard, strings.TrimSpace(purpose)}
}

func (z definitions) outputs(items []*pb.CapabilityMetric, limit int) error {
	if len(items) > limit {
		return invalid("metrics")
	}
	seen := map[string]bool{}
	uses := map[metricUse]bool{}
	for _, x := range items {
		v, e := z.reference(x.StandardId)
		if e != nil {
			return e
		}
		s := z.standards[x.StandardId]
		k := s.Code
		if x.MetricKey != nil {
			k = key(*x.MetricKey)
		}
		if seen[k] || !metricKey.MatchString(k) || !slices.Contains(s.Natures, x.Nature) || !single(x.GetName(), 100, x.Name != nil) || !single(x.GetPurpose(), 64, false) {
			return invalid("metrics." + k)
		}
		use := useOf("", x.StandardId, x.GetPurpose())
		if uses[use] {
			return invalid("metrics." + k + ".purpose")
		}
		uses[use] = true
		seen[k] = true
		x.MetricKey = &k
		x.StandardVersion = &v
	}
	return nil
}
func (z definitions) modes(items []*pb.AcquisitionMode, selected string) error {
	if len(items) == 0 || len(items) > 16 || modeOf(items, selected) == nil {
		return invalid("mode")
	}
	for i, m := range items {
		if !channelCode.MatchString(strings.ToUpper(m.Key)) || !single(m.Name, 80, true) || !single(m.GetSignal(), 64, false) || modeOf(items[:i], m.Key) != nil {
			return invalid("modes.key")
		}
		if e := parameters(m.Parameters); e != nil {
			return e
		}
		if e := z.outputs(m.Metrics, 32); e != nil {
			return e
		}
	}
	return nil
}
func validPurpose(kind, purpose string) bool {
	return has(kind, "PHYSICAL", "LOGICAL") && (has(purpose, "INTERNAL", "EXTERNAL", "BUILTIN") || kind == "PHYSICAL" && purpose == "SHARED")
}
func groupCode(g *pb.ChannelGroup, i int32) string {
	return fmt.Sprintf("%s%0*d", g.Prefix, g.Width, i)
}
func (z definitions) validate(d *pb.CapabilityDraft) error {
	if d == nil || len(d.Schemes)+len(d.LocalMetrics)+len(d.Measurements) == 0 || len(d.Schemes) > 8 {
		return invalid("draft")
	}
	if e := z.outputs(d.LocalMetrics, 64); e != nil {
		return e
	}
	for _, m := range d.Measurements {
		if !single(m.Object, 80, true) || !single(m.Signal, 80, true) || !single(m.GetPrinciple(), 80, false) || !single(m.GetAuxiliarySignal(), 80, false) || !single(m.GetReferenceRange(), 100, false) {
			return invalid("measurements")
		}
		for i, k := range m.Modes {
			if !single(k, 64, true) || slices.Contains(m.Modes[:i], k) {
				return invalid("measurements.modes")
			}
		}
		if m.StandardId != nil {
			v, e := z.reference(*m.StandardId)
			if e != nil {
				return e
			}
			m.StandardVersion = &v
		} else if m.StandardVersion != nil {
			return invalid("standardVersion")
		}
	}
	schemes := map[string]bool{}
	for _, s := range d.Schemes {
		if !single(s.Key, 64, true) || !single(s.Name, 80, true) || schemes[s.Key] || len(s.Groups) == 0 || len(s.Groups) > 32 {
			return invalid("schemes")
		}
		schemes[s.Key] = true
		groups := map[string]bool{}
		codes := map[string]string{}
		var positions, logical int64
		for _, g := range s.Groups {
			g.Prefix = strings.ToUpper(strings.TrimSpace(g.Prefix))
			if groups[g.Key] || !single(g.Key, 64, true) || !single(g.Name, 80, true) || !validPurpose(g.Kind, g.Purpose) {
				return invalid("groups.key")
			}
			groups[g.Key] = true
			if g.Kind == "PHYSICAL" {
				positions += int64(g.Count)
				if g.ParentCode != nil || g.DiscriminatorPrefix != nil {
					return invalid("parentCode")
				}
			} else {
				logical += int64(g.Count)
			}
			if positions > 512 || logical > 1024 || g.Start < 1 || g.Count < 1 || g.Start > 999999 || g.Width < 1 || g.Width > 6 || len(fmt.Sprint(g.Start+g.Count-1)) > int(g.Width) {
				return invalid("groups.count")
			}
			if e := z.modes(g.Modes, g.DefaultMode); e != nil {
				return e
			}
			for i := g.Start; i < g.Start+g.Count; i++ {
				code := groupCode(g, i)
				if !channelCode.MatchString(code) || codes[code] != "" {
					return invalid("groups.code." + code)
				}
				codes[code] = g.Purpose
			}
		}
		for _, g := range s.Groups {
			if g.Kind == "LOGICAL" && codes[g.GetParentCode()] != "SHARED" {
				return invalid("parentCode")
			}
		}
	}
	return nil
}
