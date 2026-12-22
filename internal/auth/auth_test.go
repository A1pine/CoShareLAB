package auth_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cosharelab/cosharelab/internal/auth"
)

func specs() []auth.Spec {
	return []auth.Spec{
		{Username: "admin", DisplayName: "Administrator", Role: auth.RoleAdmin},
		{Username: "lin", DisplayName: "Lin", Role: auth.RoleMember},
		{Username: "mei", DisplayName: "Mei", Role: auth.RoleMember},
		{Username: "ren", DisplayName: "Ren", Role: auth.RoleMember},
	}
}

func TestLoadOrCreatePersistsHashedAccounts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.json")
	_, credentials, err := auth.LoadOrCreate(path, specs())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(credentials) != 4 {
		t.Fatalf("credentials = %d", len(credentials))
	}
	for _, credential := range credentials {
		if len(credential.Password) < 12 {
			t.Fatalf("weak generated password for %s", credential.Username)
		}
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, credential := range credentials {
		if strings.Contains(string(raw), credential.Password) {
			t.Fatalf("plaintext password for %s leaked into the account file", credential.Username)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows reports synthesized permission bits for regular files rather than
	// the POSIX mode requested at creation.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("account file mode = %o", info.Mode().Perm())
	}

	reloaded, credentialsAgain, err := auth.LoadOrCreate(path, specs())
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(credentialsAgain) != 0 {
		t.Fatalf("reload created %d accounts", len(credentialsAgain))
	}
	if len(reloaded.ListUsers()) != 4 {
		t.Fatalf("users = %d", len(reloaded.ListUsers()))
	}

	// A password from the first run still works after reload.
	password := ""
	for _, credential := range credentials {
		if credential.Username == "lin" {
			password = credential.Password
		}
	}
	token, user, err := reloaded.Login("LIN", password)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if user.Username != "lin" || user.Role != auth.RoleMember || token == "" {
		t.Fatalf("user = %+v token=%q", user, token)
	}
	if _, ok := reloaded.Authenticate(token); !ok {
		t.Fatal("issued token must authenticate")
	}
	reloaded.Logout(token)
	if _, ok := reloaded.Authenticate(token); ok {
		t.Fatal("logged-out token must not authenticate")
	}
}

func TestLoginRejectsBadCredentials(t *testing.T) {
	service, credentials, err := auth.LoadOrCreate(filepath.Join(t.TempDir(), "a.json"), specs())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Login("lin", "wrong"); err != auth.ErrInvalidCredentials {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := service.Login("missing", credentials[0].Password); err != auth.ErrInvalidCredentials {
		t.Fatalf("err = %v", err)
	}
	var admin auth.Credential
	for _, credential := range credentials {
		if credential.Role == auth.RoleAdmin {
			admin = credential
		}
	}
	if _, user, err := service.Login(admin.Username, admin.Password); err != nil || user.Role != auth.RoleAdmin {
		t.Fatalf("admin login: %v %+v", err, user)
	}
}

func TestTokenExpiry(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	service, credentials, err := auth.LoadOrCreate(filepath.Join(t.TempDir(), "a.json"), specs()[:1],
		auth.WithTTL(time.Minute), auth.WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := service.Login(credentials[0].Username, credentials[0].Password)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(30 * time.Second)
	if _, ok := service.Authenticate(token); !ok {
		t.Fatal("token should be valid before expiry")
	}
	now = now.Add(31 * time.Second)
	if _, ok := service.Authenticate(token); ok {
		t.Fatal("token should expire")
	}
}

func TestExistingAccountsArePreservedAndMissingOnesAdded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.json")
	first, credentials, err := auth.LoadOrCreate(path, specs()[:2])
	if err != nil {
		t.Fatal(err)
	}
	password := credentials[0].Password

	second, added, err := auth.LoadOrCreate(path, specs())
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 2 {
		t.Fatalf("added = %d, want 2", len(added))
	}
	if _, _, err := second.Login(credentials[0].Username, password); err != nil {
		t.Fatalf("existing account lost: %v", err)
	}
	if len(first.ListUsers()) != 2 || len(second.ListUsers()) != 4 {
		t.Fatalf("users = %d / %d", len(first.ListUsers()), len(second.ListUsers()))
	}
}

func TestInvalidSpecs(t *testing.T) {
	if _, _, err := auth.LoadOrCreate("", []auth.Spec{{Username: "x", Role: auth.Role("root")}}); err == nil {
		t.Fatal("invalid role must fail")
	}
	if _, _, err := auth.LoadOrCreate("", []auth.Spec{
		{Username: "dup", Role: auth.RoleMember}, {Username: "DUP", Role: auth.RoleMember},
	}); err == nil {
		t.Fatal("duplicate username must fail")
	}
	if _, _, err := auth.LoadOrCreate("", []auth.Spec{{Username: " ", Role: auth.RoleMember}}); err == nil {
		t.Fatal("empty username must fail")
	}
}

func TestCorruptAccountFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := auth.LoadOrCreate(path, specs()); err == nil {
		t.Fatal("corrupt file must fail")
	}
}

func TestAdminAccountOperations(t *testing.T) {
	service, credentials, err := auth.LoadOrCreate(filepath.Join(t.TempDir(), "a.json"), specs())
	if err != nil {
		t.Fatal(err)
	}
	adminPassword := ""
	for _, credential := range credentials {
		if credential.Role == auth.RoleAdmin {
			adminPassword = credential.Password
		}
	}
	_, adminUser, err := service.Login("admin", adminPassword)
	if err != nil || adminUser.Role != auth.RoleAdmin {
		t.Fatalf("admin login: %v", err)
	}

	_, password, err := service.CreateUser(auth.Spec{
		Username: "chen", DisplayName: "Chen", Role: auth.RoleMember,
	})
	if err != nil || password == "" {
		t.Fatalf("create: %v", err)
	}
	if _, _, err := service.Login("chen", password); err != nil {
		t.Fatalf("login new user: %v", err)
	}
	if _, _, err := service.CreateUser(auth.Spec{Username: "chen", Role: auth.RoleMember}); err != auth.ErrConflict {
		t.Fatalf("duplicate = %v", err)
	}

	member := auth.RoleMember
	adminRole := auth.RoleAdmin
	if _, err := service.UpdateUser("chen", &adminRole, nil); err != nil {
		t.Fatalf("promote: %v", err)
	}
	if updated, _ := service.UserByUsername("chen"); updated.Role != auth.RoleAdmin {
		t.Fatalf("role = %s", updated.Role)
	}
	if _, err := service.UpdateUser("chen", &member, nil); err != nil {
		t.Fatalf("demote: %v", err)
	}

	token, _, err := service.Login("chen", password)
	if err != nil {
		t.Fatal(err)
	}
	disabled := true
	if _, err := service.UpdateUser("chen", nil, &disabled); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if _, ok := service.Authenticate(token); ok {
		t.Fatal("disabled user token must be revoked")
	}
	if _, _, err := service.Login("chen", password); err != auth.ErrInvalidCredentials {
		t.Fatalf("disabled login = %v", err)
	}
	enabled := false
	if _, err := service.UpdateUser("chen", nil, &enabled); err != nil {
		t.Fatal(err)
	}

	newPassword, err := service.ResetPassword("chen")
	if err != nil || newPassword == password {
		t.Fatalf("reset: %v", err)
	}
	if _, _, err := service.Login("chen", password); err != auth.ErrInvalidCredentials {
		t.Fatal("old password must fail after reset")
	}
	if _, _, err := service.Login("chen", newPassword); err != nil {
		t.Fatalf("new password: %v", err)
	}

	if err := service.DeleteUser("chen"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, _, err := service.Login("chen", newPassword); err != auth.ErrInvalidCredentials {
		t.Fatal("deleted user must not log in")
	}
	if err := service.DeleteUser("admin"); err != auth.ErrLastAdmin {
		t.Fatalf("last admin delete = %v", err)
	}

	_, _, err = service.CreateUser(auth.Spec{Username: "second", Role: auth.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteUser("admin"); err != nil {
		t.Fatalf("delete admin with peer: %v", err)
	}
}

func TestUpdateUnknownUser(t *testing.T) {
	service, _, _ := auth.LoadOrCreate("", specs())
	if _, err := service.UpdateUser("missing", nil, nil); err != auth.ErrUserNotFound {
		t.Fatalf("err = %v", err)
	}
	if _, err := service.ResetPassword("missing"); err != auth.ErrUserNotFound {
		t.Fatalf("err = %v", err)
	}
	if err := service.DeleteUser("missing"); err != auth.ErrUserNotFound {
		t.Fatalf("err = %v", err)
	}
}

func TestCreateUserRejectsInvalidUsername(t *testing.T) {
	service, _, err := auth.LoadOrCreate("", specs())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.CreateUser(auth.Spec{
		Username: "not a username!", Role: auth.RoleMember,
	}); err != auth.ErrInvalidUsername {
		t.Fatalf("invalid create = %v, want ErrInvalidUsername", err)
	}
}

func TestDeletedUsernameCannotBeReused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.json")
	service, _, err := auth.LoadOrCreate(path, specs())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.CreateUser(auth.Spec{Username: "ghost", Role: auth.RoleMember}); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteUser("ghost"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.CreateUser(auth.Spec{Username: "ghost", Role: auth.RoleMember}); err != auth.ErrConflict {
		t.Fatalf("recreate deleted username = %v, want ErrConflict", err)
	}
	reloaded, _, err := auth.LoadOrCreate(path, specs())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := reloaded.CreateUser(auth.Spec{Username: "GHOST", Role: auth.RoleMember}); err != auth.ErrConflict {
		t.Fatalf("recreate after reload = %v, want ErrConflict", err)
	}
}

func TestInviteRegistration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.json")
	service, _, err := auth.LoadOrCreate(path, specs())
	if err != nil {
		t.Fatal(err)
	}
	if !service.RegistrationEnabled() {
		t.Fatal("registration should default to enabled")
	}
	invite, code, err := service.CreateInvite("admin", 2, nil, "onboarding")
	if err != nil {
		t.Fatalf("create invite: %v", err)
	}
	if code == "" || invite.CodeHint == "" || invite.MaxUses != 2 {
		t.Fatalf("invite = %+v code=%q", invite, code)
	}
	if listed := service.ListInvites(); len(listed) != 1 || listed[0].ID != invite.ID {
		t.Fatalf("list = %+v", listed)
	}

	token, user, err := service.Register(auth.Spec{Username: "chen", DisplayName: "Chen"}, "correct-horse", code)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if user.Role != auth.RoleMember || token == "" {
		t.Fatalf("user = %+v", user)
	}
	if _, ok := service.Authenticate(token); !ok {
		t.Fatal("registration must sign the user in")
	}

	_, _, err = service.Register(auth.Spec{Username: "new"}, "correct-horse", code)
	if err != nil {
		t.Fatalf("second use: %v", err)
	}
	_, _, err = service.Register(auth.Spec{Username: "third"}, "correct-horse", code)
	if err != auth.ErrInviteExhausted {
		t.Fatalf("exhausted = %v", err)
	}

	reloaded, _, err := auth.LoadOrCreate(path, specs())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := reloaded.Login("chen", "correct-horse"); err != nil {
		t.Fatalf("persisted registration: %v", err)
	}
	invites := reloaded.ListInvites()
	if len(invites) != 1 || invites[0].Uses != 2 {
		t.Fatalf("persisted invites = %+v", invites)
	}
}

func TestInviteRejections(t *testing.T) {
	service, _, err := auth.LoadOrCreate("", specs())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Register(auth.Spec{Username: "chen"}, "correct-horse", "missing"); err != auth.ErrInviteInvalid {
		t.Fatalf("invalid = %v", err)
	}
	if _, _, err := service.Register(auth.Spec{Username: "chen"}, "short", "x"); err != auth.ErrWeakPassword {
		t.Fatalf("weak = %v", err)
	}
	if _, _, err := service.Register(auth.Spec{Username: "A!"}, "correct-horse", "x"); err != auth.ErrInvalidUsername {
		t.Fatalf("username = %v", err)
	}

	invite, code, err := service.CreateInvite("admin", 1, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RevokeInvite(invite.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Register(auth.Spec{Username: "chen"}, "correct-horse", code); err != auth.ErrInviteInvalid {
		t.Fatalf("revoked = %v", err)
	}
	if err := service.RevokeInvite("missing"); err != auth.ErrInviteNotFound {
		t.Fatalf("revoke unknown = %v", err)
	}
}

func TestInviteExpiryAndRegistrationSwitch(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	service, _, err := auth.LoadOrCreate("", specs(),
		auth.WithClock(func() time.Time { return now }), auth.WithRegistration(false))
	if err != nil {
		t.Fatal(err)
	}
	if service.RegistrationEnabled() {
		t.Fatal("registration should be disabled")
	}
	invite, code, err := service.CreateInvite("admin", 1, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Register(auth.Spec{Username: "chen"}, "correct-horse", code); err != auth.ErrRegistrationClosed {
		t.Fatalf("closed = %v", err)
	}
	_ = invite

	enabled, _, err := auth.LoadOrCreate("", specs(), auth.WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	expiry := now.Add(time.Hour)
	_, code, err = enabled.CreateInvite("admin", 1, &expiry, "")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Hour)
	if _, _, err := enabled.Register(auth.Spec{Username: "chen"}, "correct-horse", code); err != auth.ErrInviteExpired {
		t.Fatalf("expired = %v", err)
	}
}

func TestChangePasswordRotatesTokenAndPassword(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.json")
	service, credentials, err := auth.LoadOrCreate(path, specs())
	if err != nil {
		t.Fatal(err)
	}
	password := ""
	for _, credential := range credentials {
		if credential.Username == "lin" {
			password = credential.Password
		}
	}
	oldToken, _, err := service.Login("lin", password)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := service.ChangePassword("lin", "wrong", "new-password"); err != auth.ErrPasswordMismatch {
		t.Fatalf("wrong current = %v", err)
	}
	if _, err := service.ChangePassword("lin", password, "short"); err != auth.ErrWeakPassword {
		t.Fatalf("weak = %v", err)
	}
	if _, err := service.ChangePassword("lin", password, password); err != auth.ErrPasswordUnchanged {
		t.Fatalf("unchanged = %v", err)
	}

	newToken, err := service.ChangePassword("lin", password, "new-password")
	if err != nil {
		t.Fatalf("change: %v", err)
	}
	if _, ok := service.Authenticate(oldToken); ok {
		t.Fatal("old token survived password change")
	}
	if _, ok := service.Authenticate(newToken); !ok {
		t.Fatal("new token is invalid")
	}
	if _, _, err := service.Login("lin", password); err != auth.ErrInvalidCredentials {
		t.Fatal("old password still works")
	}
	if _, _, err := service.Login("lin", "new-password"); err != nil {
		t.Fatalf("new password: %v", err)
	}

	reloaded, _, err := auth.LoadOrCreate(path, specs())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := reloaded.Login("lin", "new-password"); err != nil {
		t.Fatalf("persisted password: %v", err)
	}
}
