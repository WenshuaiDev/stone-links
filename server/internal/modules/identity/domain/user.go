package domain

import (
	"math"
	"time"
)

const (
	Admin    = "USER_ROLE_ADMIN"
	Member   = "USER_ROLE_MEMBER"
	Enabled  = "USER_STATUS_ENABLED"
	Disabled = "USER_STATUS_DISABLED"
)

func ValidRole(role string) bool     { return role == Admin || role == Member }
func ValidStatus(status string) bool { return status == Enabled || status == Disabled }

type User struct {
	CreatedBy                               string
	ID, Username, DisplayName, Email, Phone string
	Role, Status                            string
	PasswordHash                            string
	Version, AuthVersion                    int64
	CreatedAt, UpdatedAt                    time.Time
	LastLoginAt                             *time.Time
}

func (u User) Ready() bool { return u.Status == Enabled && u.PasswordHash != "" && ValidRole(u.Role) }
func (u User) Admin() bool { return u.Ready() && u.Role == Admin }

func ProtectAdmins(after int64) error {
	if after < 1 {
		return Fail("LAST_ADMIN")
	}
	return nil
}

func (u *User) Bump(auth bool, at time.Time) error {
	if u.Version == math.MaxInt64 || auth && u.AuthVersion == math.MaxInt64 {
		return Fail("VERSION_EXHAUSTED")
	}
	u.Version++
	if auth {
		u.AuthVersion++
	}
	u.UpdatedAt = at
	return nil
}

func (u *User) SetStatus(status string) error {
	if !ValidStatus(status) || u.Status == status {
		return Fail("INVALID_USER_STATE")
	}
	u.Status = status
	return nil
}
func (u *User) SetRole(role string) error {
	if !ValidRole(role) {
		return Invalid("role")
	}
	if !u.Ready() || u.Role == role {
		return Fail("INVALID_USER_STATE")
	}
	u.Role = role
	return nil
}
func (u *User) Edit(name, email, phone *string) error {
	next := *u
	var err error
	if name != nil {
		if next.DisplayName, err = DisplayName(*name); err != nil {
			return err
		}
	}
	if email != nil {
		if next.Email, err = Email(*email); err != nil {
			return err
		}
	}
	if phone != nil {
		if next.Phone, err = Phone(*phone); err != nil {
			return err
		}
	}
	if next == *u {
		return Invalid("displayName")
	}
	*u = next
	return nil
}
