package application

import (
	"context"
	"time"

	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

func event(m in.Meta, action, target string) out.Audit {
	if !domain.ValidID(target) {
		target = ""
	}
	clientID := m.ClientRequestID
	if !domain.ValidID(clientID) {
		clientID = ""
	}
	e := out.Audit{RequestID: m.RequestID, ClientRequestID: clientID, ActorID: m.Principal.User.ID,
		TargetID: target, Action: action, Result: "SUCCESS", Summary: map[string]any{}}
	if action == in.BootstrapAdmin || action == in.RecoverAdmin {
		e.Summary["source"] = "cli"
	}
	return e
}

// Only names of changed fields (never their contents), status/role changes
// and management versions are permitted in a business audit.
func success(m in.Meta, action string, previous, u domain.User) out.Audit {
	e := event(m, action, u.ID)
	if action == in.SetPassword {
		e.ActorID = u.ID
	}
	fields := []string{}
	if previous.Username != u.Username {
		fields = append(fields, "username")
	}
	if previous.DisplayName != u.DisplayName {
		fields = append(fields, "displayName")
	}
	if previous.Phone != u.Phone {
		fields = append(fields, "phone")
	}
	if previous.Email != u.Email {
		fields = append(fields, "email")
	}
	if previous.Role != u.Role {
		fields = append(fields, "role")
		e.Summary["roleBefore"] = previous.Role
		e.Summary["roleAfter"] = u.Role
	}
	if previous.Status != u.Status {
		fields = append(fields, "status")
		e.Summary["statusBefore"] = previous.Status
		e.Summary["statusAfter"] = u.Status
	}
	if previous.PasswordHash != u.PasswordHash {
		fields = append(fields, "password")
	}
	if action == in.CreateUser || action == in.ResetPassword {
		fields = append(fields, "passwordGrant")
	}
	if action == in.RevokeUserSessions {
		fields = append(fields, "sessions")
	}
	e.Summary["fields"] = fields
	e.VersionBefore = previous.Version
	e.VersionAfter = u.Version
	if action == in.SetPlatformAdmin || action == in.CreateUser && u.Role == domain.Admin || action == in.BootstrapAdmin {
		e.Category = "AUTHORIZATION"
		e.Reason = safeReason(m.Reason)
	}
	e.Summary["versionBefore"] = previous.Version
	e.Summary["versionAfter"] = u.Version
	return e
}

// Best effort security events are separate from atomic business audits.
// Limit the fallback even when the original request has already expired.
func (s *Service) report(ctx context.Context, e out.Audit) {
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 500*time.Millisecond)
	defer cancel()
	if err := s.store.Append(auditCtx, e); err != nil {
		s.log.Error("audit unavailable", "requestId", e.RequestID, "clientRequestId", e.ClientRequestID,
			"action", e.Action, "result", e.Result, "reason", e.Reason)
	}
}
func (s *Service) RecordFailure(ctx context.Context, m in.Meta, action, target, reason string) {
	e := event(m, action, target)
	e.Result = "FAILURE"
	e.Reason = reason
	if reason == "OUTCOME_UNKNOWN" {
		e.Result = "UNKNOWN"
	}
	if reason == "DEPENDENCY_UNAVAILABLE" || reason == "VERSION_EXHAUSTED" || reason == "INTERNAL" || e.Result == "UNKNOWN" {
		s.log.Error("identity intervention required", "requestId", m.RequestID, "action", action, "reason", reason)
	}
	s.report(ctx, e)
}
func (s *Service) failed(ctx context.Context, m in.Meta, action, target string, err *error) {
	if *err != nil {
		s.RecordFailure(ctx, m, action, target, failureReason(*err))
	}
}
