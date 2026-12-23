package http

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	common "stone-links/server/gen/common/v1"
	"stone-links/server/internal/middleware"
	"stone-links/server/internal/modules/identity/port/inbound"
)

const media = "application/protojson"

var wire = protojson.MarshalOptions{EmitDefaultValues: true}

var reasons = map[string]struct {
	code    int
	message string
}{
	"STATE_CONFLICT":           {409, "当前业务状态不允许此操作"},
	"TARGET_NOT_FOUND":         {404, "目标不存在或不可见"},
	"PROTECTED_OPERATION":      {403, "受保护的操作"},
	"PREVIEW_STALE":            {409, "预览已失效，请重新预览"},
	"ROLE_NAME_TAKEN":          {409, "角色名称已被使用"},
	"ROLE_IN_USE":              {409, "角色仍有授权记录"},
	"INVALID_ROLE_STATE":       {409, "当前角色状态不允许此操作"},
	"INVALID_GRANT_STATE":      {409, "当前授权状态不允许此操作"},
	"DUPLICATE_GRANT":          {409, "相同范围的授权有效期重叠"},
	"SCOPE_STALE":              {409, "范围已变化，请重新选择"},
	"INVALID_ARGUMENT":         {400, "请检查请求字段"},
	"PASSWORD_POLICY":          {400, "新密码不符合要求"},
	"INVALID_PASSWORD_TOKEN":   {400, "凭证无效或已过期，请联系管理员重发"},
	"INVALID_CREDENTIALS":      {401, "用户名或密码错误"},
	"SESSION_INVALID":          {401, "会话已失效，请重新登录"},
	"FORBIDDEN":                {403, "当前账号没有操作权限"},
	"SELF_OPERATION_FORBIDDEN": {403, "不能对本人执行该操作"},
	"CSRF_REJECTED":            {403, "请求来源或会话校验失败"},
	"CURRENT_PASSWORD_INVALID": {403, "当前密码错误"},
	"USER_NOT_FOUND":           {404, "用户不存在"},
	"ROUTE_NOT_FOUND":          {404, "接口不存在"},
	"METHOD_NOT_ALLOWED":       {405, "请求方法不支持"},
	"NOT_ACCEPTABLE":           {406, "请使用 ProtoJSON 响应类型"},
	"PAYLOAD_TOO_LARGE":        {413, "请求内容过大"},
	"UNSUPPORTED_MEDIA_TYPE":   {415, "请使用 ProtoJSON 请求类型"},
	"USERNAME_TAKEN":           {409, "该用户名已被占用"},
	"VERSION_CONFLICT":         {409, "资料已更新，请重新核对"},
	"INVALID_USER_STATE":       {409, "当前账号状态不允许此操作"},
	"LAST_MAINTAINER":          {409, "至少保留一名具备永久维护权限的可用账号"},
	"ALREADY_SIGNED_IN":        {409, "请先退出当前账号"},
	"VERSION_EXHAUSTED":        {409, "版本已达上限，请联系维护人员"},
	"RATE_LIMITED":             {429, "操作过于频繁，请稍后重试"},
	"INTERNAL":                 {500, "服务内部错误"},
	"DEPENDENCY_UNAVAILABLE":   {503, "服务暂不可用，请稍后检查"},
	"OUTCOME_UNKNOWN":          {503, "结果待核对，请勿重复提交"},
}

func invalid(field string) error { return &inbound.Error{Reason: "INVALID_ARGUMENT", Field: field} }
func fail(reason string) error   { return &inbound.Error{Reason: reason} }
func encode(w http.ResponseWriter, _ *http.Request, response any) error {
	data, err := wire.Marshal(response.(proto.Message))
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", media)
	// Delivery can fail after a confirmed commit. Never write a second response.
	_, _ = w.Write(data)
	return nil
}

func encodeError(w http.ResponseWriter, r *http.Request, err error) {
	var business *inbound.Error
	if !errors.As(err, &business) {
		reason := "INTERNAL"
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			reason = "DEPENDENCY_UNAVAILABLE"
		}
		business = &inbound.Error{Reason: reason}
	}
	middleware.SetReason(r.Context(), business)
	reason := business.Reason
	info, ok := reasons[reason]
	if !ok || (reason == "STATE_CONFLICT") != (business.DetailCode != "") {
		reason = "INTERNAL"
		info = reasons[reason]
	}
	if info.code == 429 {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, business.RetryAfter)))
	}
	reply := &common.ApiError{Code: int32(info.code), Reason: common.ErrorReason(common.ErrorReason_value["ERROR_REASON_"+reason]), Message: info.message, RequestId: w.Header().Get("X-Request-Id")}
	if reason == "STATE_CONFLICT" {
		reply.DetailCode = &business.DetailCode
	}
	if business.Field != "" {
		reply.Violations = []*common.FieldViolation{{Field: business.Field, Message: info.message}}
	}
	data, _ := wire.Marshal(reply)
	w.Header().Del("Set-Cookie")
	if name := middleware.SessionCookie(r.Context()); reason == "SESSION_INVALID" && name != "" {
		http.SetCookie(w, &http.Cookie{Name: name, Path: "/", HttpOnly: true, Secure: name != "admin_local_sid", SameSite: http.SameSiteLaxMode, MaxAge: -1})
	}
	w.Header().Set("Content-Type", media)
	w.WriteHeader(info.code)
	_, _ = w.Write(data)
}
