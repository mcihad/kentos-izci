package api_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	apiv1 "github.com/mcihad/kentos-izci/gen/izci/api/v1"
	"github.com/mcihad/kentos-izci/gen/izci/api/v1/apiv1connect"
	"github.com/mcihad/kentos-izci/internal/api"
	"github.com/mcihad/kentos-izci/internal/auth"
	"github.com/mcihad/kentos-izci/internal/config"
	"github.com/mcihad/kentos-izci/internal/db"
	"github.com/mcihad/kentos-izci/internal/ingest"
	"github.com/mcihad/kentos-izci/internal/realtime"
	"github.com/mcihad/kentos-izci/internal/secret"
	"github.com/mcihad/kentos-izci/internal/testutil"
)

// testSetupToken is the setup code of test servers (IZCI_SETUP_TOKEN).
const testSetupToken = "TEST-SETUP-CODE"

type env struct {
	srv      *httptest.Server
	cfg      *config.Config
	db       *db.DB
	log      *slog.Logger
	hub      *realtime.Hub
	pipeline *ingest.Pipeline
	box      *secret.Box
}

// envOption adds collaborators (AI runner, GitHub access) before mounting.
type envOption func(e *env, d *api.Deps)

func newEnv(t *testing.T, opts ...envOption) *env {
	t.Helper()
	database := testutil.NewDB(t)
	cfg := &config.Config{
		Env: config.EnvTest, PublicURL: "http://izci.test",
		Auth:      config.AuthConfig{Signup: "invite", SessionTTL: time.Hour, PasswordLogin: true, InvitationTTL: time.Hour, SetupToken: config.Secret(testSetupToken)},
		Retention: config.RetentionConfig{Days: 30, PremakeDays: 2},
	}
	box, _ := secret.NewBox(make([]byte, 32))
	log := slog.New(slog.NewTextHandler(testLog{t}, &slog.HandlerOptions{Level: slog.LevelError}))
	svc := auth.NewService(database, cfg, box, log)
	hub := realtime.NewHub()
	pipeline := ingest.NewPipeline(database, log, ingest.PipelineConfig{Shards: 2, QueueSize: 1000, BatchSize: 200, PublicURL: cfg.PublicURL},
		ingest.Hooks{AfterCommit: func(b *ingest.Batch) { hub.Publish(realtime.FromBatch(b, cfg.PublicURL)...) }})
	pipeline.Start()
	t.Cleanup(func() { _ = pipeline.Close(context.Background()) })
	done := make(chan struct{})
	mux := http.NewServeMux()
	e := &env{cfg: cfg, db: database, log: log, hub: hub, pipeline: pipeline, box: box}
	deps := api.Deps{DB: database, Auth: svc, Config: cfg, Log: log, Hub: hub, Pipeline: pipeline,
		Keys: ingest.NewKeyResolver(database, time.Minute), StreamsDone: done}
	for _, o := range opts {
		o(e, &deps)
	}
	if _, err := api.Mount(mux.Handle, deps); err != nil {
		t.Fatal(err)
	}
	e.srv = httptest.NewServer(mux)
	t.Cleanup(func() {
		close(done)
		e.srv.Close()
	})
	return e
}

// testLog writes server error logs into the test output.
type testLog struct{ t *testing.T }

func (l testLog) Write(p []byte) (int, error) {
	l.t.Helper()
	l.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

// client is a browser-like API client with its own cookie jar.
type client struct {
	auth      apiv1connect.AuthServiceClient
	user      apiv1connect.UserServiceClient
	org       apiv1connect.OrganizationServiceClient
	project   apiv1connect.ProjectServiceClient
	issue     apiv1connect.IssueServiceClient
	event     apiv1connect.EventServiceClient
	customer  apiv1connect.CustomerServiceClient
	dashboard apiv1connect.DashboardServiceClient
	admin     apiv1connect.AdminServiceClient
	alert     apiv1connect.AlertServiceClient
	ai        apiv1connect.AiServiceClient
	integ     apiv1connect.IntegrationServiceClient
	feedback  apiv1connect.FeedbackServiceClient
	monitor   apiv1connect.MonitorServiceClient
	uptime    apiv1connect.UptimeServiceClient
	trace     apiv1connect.TraceServiceClient
	symbol    apiv1connect.SymbolServiceClient
	ownership apiv1connect.OwnershipServiceClient
	privacy   apiv1connect.PrivacyServiceClient
	view      apiv1connect.ViewServiceClient
	hc        *http.Client
	hdr       map[string]string
}

func (e *env) client(hdr map[string]string) *client {
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar}
	opt := connect.WithInterceptors(headerInterceptor(hdr))
	return &client{
		auth:      apiv1connect.NewAuthServiceClient(hc, e.srv.URL, opt),
		user:      apiv1connect.NewUserServiceClient(hc, e.srv.URL, opt),
		org:       apiv1connect.NewOrganizationServiceClient(hc, e.srv.URL, opt),
		project:   apiv1connect.NewProjectServiceClient(hc, e.srv.URL, opt),
		issue:     apiv1connect.NewIssueServiceClient(hc, e.srv.URL, opt),
		event:     apiv1connect.NewEventServiceClient(hc, e.srv.URL, opt),
		customer:  apiv1connect.NewCustomerServiceClient(hc, e.srv.URL, opt),
		dashboard: apiv1connect.NewDashboardServiceClient(hc, e.srv.URL, opt),
		admin:     apiv1connect.NewAdminServiceClient(hc, e.srv.URL, opt),
		alert:     apiv1connect.NewAlertServiceClient(hc, e.srv.URL, opt),
		ai:        apiv1connect.NewAiServiceClient(hc, e.srv.URL, opt),
		integ:     apiv1connect.NewIntegrationServiceClient(hc, e.srv.URL, opt),
		feedback:  apiv1connect.NewFeedbackServiceClient(hc, e.srv.URL, opt),
		monitor:   apiv1connect.NewMonitorServiceClient(hc, e.srv.URL, opt),
		uptime:    apiv1connect.NewUptimeServiceClient(hc, e.srv.URL, opt),
		trace:     apiv1connect.NewTraceServiceClient(hc, e.srv.URL, opt),
		symbol:    apiv1connect.NewSymbolServiceClient(hc, e.srv.URL, opt),
		ownership: apiv1connect.NewOwnershipServiceClient(hc, e.srv.URL, opt),
		privacy:   apiv1connect.NewPrivacyServiceClient(hc, e.srv.URL, opt),
		view:      apiv1connect.NewViewServiceClient(hc, e.srv.URL, opt),
		hc:        hc,
		hdr:       hdr,
	}
}

type headerInterceptor map[string]string

func (h headerInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		for k, v := range h {
			req.Header().Set(k, v)
		}
		return next(ctx, req)
	}
}
func (h headerInterceptor) WrapStreamingClient(n connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		conn := n(ctx, spec)
		for k, v := range h {
			conn.RequestHeader().Set(k, v)
		}
		return conn
	}
}
func (h headerInterceptor) WrapStreamingHandler(n connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return n
}

func reason(err error) apiv1.ErrorReason {
	var cerr *connect.Error
	if !errors.As(err, &cerr) {
		return apiv1.ErrorReason_ERROR_REASON_UNSPECIFIED
	}
	for _, d := range cerr.Details() {
		if v, derr := d.Value(); derr == nil {
			if ed, ok := v.(*apiv1.ErrorDetail); ok {
				return ed.GetReason()
			}
		}
	}
	return apiv1.ErrorReason_ERROR_REASON_UNSPECIFIED
}

func field(err error) string {
	var cerr *connect.Error
	if errors.As(err, &cerr) {
		for _, d := range cerr.Details() {
			if v, derr := d.Value(); derr == nil {
				if ed, ok := v.(*apiv1.ErrorDetail); ok {
					return ed.GetField()
				}
			}
		}
	}
	return ""
}

func req[T any](m *T) *connect.Request[T] { return connect.NewRequest(m) }

func TestSetupLoginAndSessions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin := e.client(map[string]string{"Izci-Org": "kentos"})

	st, err := admin.auth.GetSetupState(ctx, req(&apiv1.GetSetupStateRequest{}))
	if err != nil || !st.Msg.GetSetupRequired() {
		t.Fatalf("setup state: %v %v", st, err)
	}
	if _, err := admin.auth.CompleteSetup(ctx, req(&apiv1.CompleteSetupRequest{SetupToken: testSetupToken, Name: "Ayşe", Email: "ayse@example.com",
		Password: "123", OrganizationName: "KentOS", OrganizationSlug: "kentos", ProjectName: "Kalem"})); reason(err) != apiv1.ErrorReason_ERROR_REASON_INVALID_ARGUMENT || field(err) != "password" {
		t.Fatalf("short password must fail validation on the password field: %v (%s)", err, field(err))
	}
	// Whoever reaches a new server first cannot take it over without the
	// code from its log; case, spaces and dashes do not matter.
	for _, code := range []string{"", "WRONG-CODE"} {
		if _, err := admin.auth.CompleteSetup(ctx, req(&apiv1.CompleteSetupRequest{SetupToken: code, Name: "Ayşe", Email: "ayse@example.com",
			Password: "uzun ve güçlü parola", OrganizationName: "KentOS", OrganizationSlug: "kentos", ProjectName: "Kalem"})); reason(err) != apiv1.ErrorReason_ERROR_REASON_SETUP_TOKEN_INVALID {
			t.Fatalf("setup code %q: %v", code, err)
		}
	}
	setup, err := admin.auth.CompleteSetup(ctx, req(&apiv1.CompleteSetupRequest{SetupToken: " test setupcode ", Name: "Ayşe Yılmaz", Email: "Ayse@Example.com",
		Password: "uzun ve güçlü parola", OrganizationName: "KentOS", OrganizationSlug: "kentos", ProjectName: "KentOS Kalem", ProjectPlatform: "dotnet"}))
	if err != nil {
		t.Fatalf("complete setup: %v", err)
	}
	if !setup.Msg.GetSession().GetUser().GetSuperadmin() || setup.Msg.GetProjectSlug() != "kentos-kalem" || !strings.HasPrefix(setup.Msg.GetApiKey(), "izk_") {
		t.Fatalf("setup response: %v", setup.Msg)
	}
	if _, err := admin.auth.CompleteSetup(ctx, req(&apiv1.CompleteSetupRequest{SetupToken: testSetupToken, Name: "X", Email: "x@example.com",
		Password: "uzun ve güçlü parola", OrganizationName: "X", OrganizationSlug: "xx", ProjectName: "X"})); reason(err) != apiv1.ErrorReason_ERROR_REASON_SETUP_COMPLETED {
		t.Fatalf("second setup: %v", err)
	}

	// The cookie from setup authenticates.
	sess, err := admin.auth.GetSession(ctx, req(&apiv1.GetSessionRequest{}))
	if err != nil || sess.Msg.GetSession().GetUser().GetEmail() != "ayse@example.com" || sess.Msg.GetSession().GetMemberships()[0].GetRole() != apiv1.Role_ROLE_OWNER {
		t.Fatalf("session: %v %v", sess, err)
	}
	org, err := admin.org.GetOrganization(ctx, req(&apiv1.GetOrganizationRequest{}))
	if err != nil || org.Msg.GetOrganization().GetProjectCount() != 1 || org.Msg.GetOrganization().GetSettings().GetTimezone() != "Europe/Istanbul" {
		t.Fatalf("organization: %v %v", org, err)
	}

	if _, err := admin.auth.Logout(ctx, req(&apiv1.LogoutRequest{})); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.auth.GetSession(ctx, req(&apiv1.GetSessionRequest{})); reason(err) != apiv1.ErrorReason_ERROR_REASON_UNAUTHENTICATED {
		t.Fatalf("after logout: %v", err)
	}

	if _, err := admin.auth.Login(ctx, req(&apiv1.LoginRequest{Email: "ayse@example.com", Password: "wrong password!"})); reason(err) != apiv1.ErrorReason_ERROR_REASON_INVALID_CREDENTIALS {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := admin.auth.Login(ctx, req(&apiv1.LoginRequest{Email: "AYSE@example.com", Password: "uzun ve güçlü parola"})); err != nil {
		t.Fatalf("login: %v", err)
	}

	// Personal access tokens: bound to the org, read-only scope.
	tok, err := admin.user.CreateAccessToken(ctx, req(&apiv1.CreateAccessTokenRequest{Name: "cli", Organization: "kentos",
		Scopes: []apiv1.TokenScope{apiv1.TokenScope_TOKEN_SCOPE_READ}}))
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	bot := e.client(map[string]string{"Authorization": "Bearer " + tok.Msg.GetSecret()})
	if o, err := bot.org.GetOrganization(ctx, req(&apiv1.GetOrganizationRequest{})); err != nil || o.Msg.GetOrganization().GetSlug() != "kentos" {
		t.Fatalf("token without Izci-Org must use its organization: %v %v", o, err)
	}
	if _, err := bot.org.UpdateOrganization(ctx, req(&apiv1.UpdateOrganizationRequest{Name: "Hacked"})); reason(err) != apiv1.ErrorReason_ERROR_REASON_PERMISSION_DENIED {
		t.Fatalf("read-only token must not write: %v", err)
	}
	if _, err := bot.user.CreateAccessToken(ctx, req(&apiv1.CreateAccessTokenRequest{Name: "x", Scopes: []apiv1.TokenScope{apiv1.TokenScope_TOKEN_SCOPE_READ}})); err == nil {
		t.Fatal("tokens must not mint tokens")
	}
	if _, err := admin.user.RevokeAccessToken(ctx, req(&apiv1.RevokeAccessTokenRequest{Id: tok.Msg.GetToken().GetId()})); err != nil {
		t.Fatal(err)
	}
	if _, err := bot.org.GetOrganization(ctx, req(&apiv1.GetOrganizationRequest{})); reason(err) != apiv1.ErrorReason_ERROR_REASON_UNAUTHENTICATED {
		t.Fatalf("revoked token: %v", err)
	}

	// Login throttling.
	attacker := e.client(nil)
	var last error
	for range 12 {
		_, last = attacker.auth.Login(ctx, req(&apiv1.LoginRequest{Email: "target@example.com", Password: "guess-guess"}))
	}
	if reason(last) != apiv1.ErrorReason_ERROR_REASON_TOO_MANY_ATTEMPTS {
		t.Fatalf("expected throttling, got %v", last)
	}
}

func TestInvitationsRolesAndTenancy(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.client(map[string]string{"Izci-Org": "kentos"})
	if _, err := owner.auth.CompleteSetup(ctx, req(&apiv1.CompleteSetupRequest{SetupToken: testSetupToken, Name: "Owner", Email: "owner@example.com",
		Password: "uzun ve güçlü parola", OrganizationName: "KentOS", OrganizationSlug: "kentos", ProjectName: "Kalem"})); err != nil {
		t.Fatal(err)
	}
	inv, err := owner.org.InviteMember(ctx, req(&apiv1.InviteMemberRequest{Email: "Mehmet@Example.com", Role: apiv1.Role_ROLE_MEMBER}))
	if err != nil {
		t.Fatalf("invite: %v", err)
	}
	url := inv.Msg.GetInvitation().GetUrl()
	token := url[strings.LastIndex(url, "/")+1:]
	if !strings.HasPrefix(url, "http://izci.test/invite/izi_") {
		t.Fatalf("invitation url: %s", url)
	}

	guest := e.client(map[string]string{"Izci-Org": "kentos"})
	info, err := guest.auth.GetInvitation(ctx, req(&apiv1.GetInvitationRequest{Token: token}))
	if err != nil || info.Msg.GetInvitation().GetOrganization().GetName() != "KentOS" || info.Msg.GetAccountExists() {
		t.Fatalf("get invitation: %v %v", info, err)
	}
	acc, err := guest.auth.AcceptInvitation(ctx, req(&apiv1.AcceptInvitationRequest{Token: token, Name: "Mehmet", Password: "mehmetin parolası"}))
	if err != nil || acc.Msg.GetSession().GetMemberships()[0].GetRole() != apiv1.Role_ROLE_MEMBER {
		t.Fatalf("accept: %v %v", acc, err)
	}
	if _, err := guest.auth.AcceptInvitation(ctx, req(&apiv1.AcceptInvitationRequest{Token: token})); reason(err) != apiv1.ErrorReason_ERROR_REASON_INVITATION_INVALID {
		t.Fatalf("reused invitation: %v", err)
	}

	members, err := guest.org.ListMembers(ctx, req(&apiv1.ListMembersRequest{}))
	if err != nil || len(members.Msg.GetMembers()) != 2 || len(members.Msg.GetInvitations()) != 0 {
		t.Fatalf("member view of members: %v %v", members, err)
	}
	ownerID := ""
	for _, m := range members.Msg.GetMembers() {
		if m.GetRole() == apiv1.Role_ROLE_OWNER {
			ownerID = m.GetUser().GetId()
		}
	}
	if _, err := guest.org.UpdateMember(ctx, req(&apiv1.UpdateMemberRequest{UserId: ownerID, Role: apiv1.Role_ROLE_VIEWER})); reason(err) != apiv1.ErrorReason_ERROR_REASON_PERMISSION_DENIED {
		t.Fatalf("member changing roles: %v", err)
	}
	if _, err := owner.org.UpdateMember(ctx, req(&apiv1.UpdateMemberRequest{UserId: ownerID, Role: apiv1.Role_ROLE_ADMIN})); reason(err) != apiv1.ErrorReason_ERROR_REASON_LAST_OWNER {
		t.Fatalf("last owner demotion: %v", err)
	}

	// A second organization is invisible to members of the first.
	if _, err := owner.org.CreateOrganization(ctx, req(&apiv1.CreateOrganizationRequest{Name: "Başka", Slug: "baska"})); err != nil {
		t.Fatalf("create org: %v", err)
	}
	other := e.client(map[string]string{"Izci-Org": "baska"})
	if _, err := other.auth.Login(ctx, req(&apiv1.LoginRequest{Email: "mehmet@example.com", Password: "mehmetin parolası"})); err != nil {
		t.Fatal(err)
	}
	if _, err := other.org.GetOrganization(ctx, req(&apiv1.GetOrganizationRequest{})); reason(err) != apiv1.ErrorReason_ERROR_REASON_ORGANIZATION_REQUIRED {
		t.Fatalf("cross-tenant access: %v", err)
	}
	noOrg := e.client(nil)
	noOrg.auth.Login(ctx, req(&apiv1.LoginRequest{Email: "mehmet@example.com", Password: "mehmetin parolası"}))
	if _, err := noOrg.org.GetOrganization(ctx, req(&apiv1.GetOrganizationRequest{})); reason(err) != apiv1.ErrorReason_ERROR_REASON_ORGANIZATION_REQUIRED {
		t.Fatalf("missing Izci-Org: %v", err)
	}

	usage, err := owner.org.GetUsage(ctx, req(&apiv1.GetUsageRequest{}))
	if err != nil || usage.Msg.GetMonth() == "" {
		t.Fatalf("usage: %v %v", usage, err)
	}
	audit, err := owner.org.ListAuditLog(ctx, req(&apiv1.ListAuditLogRequest{PageSize: 2}))
	if err != nil || len(audit.Msg.GetEntries()) != 2 || audit.Msg.GetNextPageToken() == "" {
		t.Fatalf("audit page: %v %v", audit, err)
	}
	next, err := owner.org.ListAuditLog(ctx, req(&apiv1.ListAuditLogRequest{PageSize: 10, PageToken: audit.Msg.GetNextPageToken()}))
	if err != nil || len(next.Msg.GetEntries()) == 0 || next.Msg.GetEntries()[0].GetId() == audit.Msg.GetEntries()[1].GetId() {
		t.Fatalf("audit next page: %v %v", next, err)
	}
}

// TestPublicAuthIsCheap checks that unauthenticated requests that cannot
// succeed are refused before the expensive password hash, and that each
// client address gets a limited number of them.
func TestPublicAuthIsCheap(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.client(map[string]string{"Izci-Org": "kentos"})
	if _, err := owner.auth.CompleteSetup(ctx, req(&apiv1.CompleteSetupRequest{SetupToken: testSetupToken, Name: "Owner", Email: "owner@example.com",
		Password: "uzun ve güçlü parola", OrganizationName: "KentOS", OrganizationSlug: "kentos", ProjectName: "Kalem"})); err != nil {
		t.Fatal(err)
	}
	guest := e.client(nil)
	// A weak password would be the first complaint if the password were
	// processed before the invitation.
	if _, err := guest.auth.AcceptInvitation(ctx, req(&apiv1.AcceptInvitationRequest{Token: "izi_doesnotexistdoesnotexist00000", Password: "123"})); reason(err) != apiv1.ErrorReason_ERROR_REASON_INVITATION_INVALID {
		t.Fatalf("unknown invitation: %v", err)
	}
	if _, err := guest.auth.CompleteSetup(ctx, req(&apiv1.CompleteSetupRequest{Name: "X", Email: "x@example.com", Password: "uzun ve güçlü parola",
		OrganizationName: "X", OrganizationSlug: "xx", ProjectName: "X"})); reason(err) != apiv1.ErrorReason_ERROR_REASON_SETUP_COMPLETED {
		t.Fatalf("setup after setup, without a code: %v", err)
	}
	var last error
	for range 40 {
		_, last = guest.auth.AcceptInvitation(ctx, req(&apiv1.AcceptInvitationRequest{Token: "izi_doesnotexistdoesnotexist00000",
			Password: "uzun ve güçlü parola"}))
		if reason(last) == apiv1.ErrorReason_ERROR_REASON_TOO_MANY_ATTEMPTS {
			break
		}
	}
	if reason(last) != apiv1.ErrorReason_ERROR_REASON_TOO_MANY_ATTEMPTS {
		t.Fatalf("guessing invitations is not limited: %v", last)
	}
}

// TestReauthentication checks that sensitive changes need a session that
// proved its user's identity in the last minutes.
func TestReauthentication(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.client(map[string]string{"Izci-Org": "kentos"})
	const password = "uzun ve güçlü parola"
	if _, err := owner.auth.CompleteSetup(ctx, req(&apiv1.CompleteSetupRequest{SetupToken: testSetupToken, Name: "Owner", Email: "owner@example.com",
		Password: password, OrganizationName: "KentOS", OrganizationSlug: "kentos", ProjectName: "Kalem"})); err != nil {
		t.Fatal(err)
	}
	age := func() {
		t.Helper()
		if _, err := e.db.Pool.Exec(ctx, `UPDATE sessions SET reauthenticated_at = now() - interval '1 hour'`); err != nil {
			t.Fatal(err)
		}
	}
	newToken := func(c *client) error {
		_, err := c.user.CreateAccessToken(ctx, req(&apiv1.CreateAccessTokenRequest{Name: "cli", Scopes: []apiv1.TokenScope{apiv1.TokenScope_TOKEN_SCOPE_READ, apiv1.TokenScope_TOKEN_SCOPE_WRITE}}))
		return err
	}
	// A fresh sign-in is recent enough.
	if err := newToken(owner); err != nil {
		t.Fatalf("token right after sign-in: %v", err)
	}
	age()
	if err := newToken(owner); reason(err) != apiv1.ErrorReason_ERROR_REASON_REAUTHENTICATION_REQUIRED {
		t.Fatalf("token from an old session: %v", err)
	}
	if _, err := owner.user.BeginTwoFactorSetup(ctx, req(&apiv1.BeginTwoFactorSetupRequest{})); reason(err) != apiv1.ErrorReason_ERROR_REASON_REAUTHENTICATION_REQUIRED {
		t.Fatalf("two-factor setup from an old session: %v", err)
	}
	if _, err := owner.auth.Reauthenticate(ctx, req(&apiv1.ReauthenticateRequest{Password: "yanlış parola"})); reason(err) != apiv1.ErrorReason_ERROR_REASON_INVALID_CREDENTIALS {
		t.Fatalf("wrong password: %v", err)
	}
	res, err := owner.auth.Reauthenticate(ctx, req(&apiv1.ReauthenticateRequest{Password: password}))
	if err != nil || time.Since(res.Msg.GetReauthenticatedAt().AsTime()) > time.Minute {
		t.Fatalf("reauthenticate: %v %v", res, err)
	}
	if err := newToken(owner); err != nil {
		t.Fatalf("token after re-authentication: %v", err)
	}
	sess, _ := owner.auth.GetSession(ctx, req(&apiv1.GetSessionRequest{}))
	if sess.Msg.GetSession().GetReauthenticatedAt() == nil {
		t.Fatal("session lacks reauthenticated_at")
	}

	// Access tokens neither re-authenticate nor change passwords.
	tok, err := owner.user.CreateAccessToken(ctx, req(&apiv1.CreateAccessTokenRequest{Name: "bot", Scopes: []apiv1.TokenScope{apiv1.TokenScope_TOKEN_SCOPE_READ, apiv1.TokenScope_TOKEN_SCOPE_WRITE}}))
	if err != nil {
		t.Fatal(err)
	}
	bot := e.client(map[string]string{"Authorization": "Bearer " + tok.Msg.GetSecret()})
	if _, err := bot.auth.Reauthenticate(ctx, req(&apiv1.ReauthenticateRequest{Password: password})); reason(err) != apiv1.ErrorReason_ERROR_REASON_PERMISSION_DENIED {
		t.Fatalf("token re-authenticating: %v", err)
	}
	if _, err := bot.auth.ChangePassword(ctx, req(&apiv1.ChangePasswordRequest{CurrentPassword: password, NewPassword: "yepyeni uzun parola"})); reason(err) != apiv1.ErrorReason_ERROR_REASON_PERMISSION_DENIED {
		t.Fatalf("token changing the password: %v", err)
	}

}

// TestSessionLifetime checks that use extends a session only up to its
// absolute lifetime (AUTH_SESSION_MAX_AGE; in tests the 1h TTL).
func TestSessionLifetime(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.client(map[string]string{"Izci-Org": "kentos"})
	if _, err := owner.auth.CompleteSetup(ctx, req(&apiv1.CompleteSetupRequest{SetupToken: testSetupToken, Name: "Owner", Email: "owner@example.com",
		Password: "uzun ve güçlü parola", OrganizationName: "KentOS", OrganizationSlug: "kentos", ProjectName: "Kalem"})); err != nil {
		t.Fatal(err)
	}
	// Close to its end a used session is extended only to it.
	if _, err := e.db.Pool.Exec(ctx, `UPDATE sessions SET created_at = now() - interval '59 minutes', last_seen_at = now() - interval '5 minutes'`); err != nil {
		t.Fatal(err)
	}
	res, err := owner.auth.GetSession(ctx, req(&apiv1.GetSessionRequest{}))
	if err != nil {
		t.Fatalf("session near its end: %v", err)
	}
	if left := time.Until(res.Msg.GetSession().GetExpiresAt().AsTime()); left > 2*time.Minute || left <= 0 {
		t.Fatalf("a used session must not outlive its absolute lifetime: %s left", left)
	}
	var capped bool
	if err := e.db.Pool.QueryRow(ctx, `SELECT bool_and(expires_at <= created_at + interval '1 hour') FROM sessions`).Scan(&capped); err != nil || !capped {
		t.Fatalf("stored expiry past the absolute lifetime: %v", err)
	}
	// Past it the session is over, even if its expiry says otherwise.
	if _, err := e.db.Pool.Exec(ctx, `UPDATE sessions SET created_at = now() - interval '2 hours', expires_at = now() + interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.auth.GetSession(ctx, req(&apiv1.GetSessionRequest{})); reason(err) != apiv1.ErrorReason_ERROR_REASON_UNAUTHENTICATED {
		t.Fatalf("session past its absolute lifetime: %v", err)
	}
}
