package api

import (
	apiv1 "github.com/mcihad/kentos-izci/gen/izci/api/v1"
	c "github.com/mcihad/kentos-izci/gen/izci/api/v1/apiv1connect"
)

// rule is the authorization requirement of one procedure.
type rule struct {
	// public procedures need no credentials.
	public bool
	// optional procedures authenticate when credentials are present.
	optional bool
	// org procedures run inside the organization named by Izci-Org.
	org bool
	// role is the minimum role inside the organization.
	role apiv1.Role
	// superadmin procedures require an instance administrator.
	superadmin bool
	// scope is the personal access token scope required.
	scope apiv1.TokenScope
}

const (
	viewer = apiv1.Role_ROLE_VIEWER
	member = apiv1.Role_ROLE_MEMBER
	admin  = apiv1.Role_ROLE_ADMIN
	owner  = apiv1.Role_ROLE_OWNER

	read    = apiv1.TokenScope_TOKEN_SCOPE_READ
	write   = apiv1.TokenScope_TOKEN_SCOPE_WRITE
	aiScope = apiv1.TokenScope_TOKEN_SCOPE_AI
)

func orgRule(role apiv1.Role, scope apiv1.TokenScope) rule {
	return rule{org: true, role: role, scope: scope}
}

// rules maps every izci.api.v1 procedure to its requirement. A test fails
// when a procedure is missing, so new RPCs cannot ship unauthorized.
var rules = map[string]rule{
	// AuthService
	c.AuthServiceGetSetupStateProcedure:        {public: true},
	c.AuthServiceCompleteSetupProcedure:        {public: true},
	c.AuthServiceListAuthProvidersProcedure:    {public: true},
	c.AuthServiceLoginProcedure:                {public: true},
	c.AuthServiceVerifyTwoFactorProcedure:      {public: true},
	c.AuthServiceLogoutProcedure:               {optional: true},
	c.AuthServiceGetSessionProcedure:           {scope: read},
	c.AuthServiceChangePasswordProcedure:       {scope: write},
	c.AuthServiceReauthenticateProcedure:       {scope: write}, // browser sessions only (checked in the handler)
	c.AuthServiceSignUpProcedure:               {public: true},
	c.AuthServiceVerifySignupProcedure:         {public: true},
	c.AuthServiceRequestPasswordResetProcedure: {public: true},
	c.AuthServiceResetPasswordProcedure:        {public: true},
	c.AuthServiceGetInvitationProcedure:        {public: true},
	c.AuthServiceAcceptInvitationProcedure:     {optional: true},

	// OrganizationService
	c.OrganizationServiceGetOrganizationProcedure:    orgRule(viewer, read),
	c.OrganizationServiceCreateOrganizationProcedure: {scope: write},
	c.OrganizationServiceUpdateOrganizationProcedure: orgRule(admin, write),
	c.OrganizationServiceListMembersProcedure:        orgRule(viewer, read),
	c.OrganizationServiceInviteMemberProcedure:       orgRule(admin, write),
	c.OrganizationServiceRevokeInvitationProcedure:   orgRule(admin, write),
	c.OrganizationServiceUpdateMemberProcedure:       orgRule(admin, write),
	c.OrganizationServiceRemoveMemberProcedure:       orgRule(viewer, write), // self-removal; others need admin (checked in handler)
	c.OrganizationServiceGetUsageProcedure:           orgRule(viewer, read),
	c.OrganizationServiceListAuditLogProcedure:       orgRule(admin, read),
	// Browser sessions only (checked in the handler).
	c.OrganizationServiceDeleteOrganizationProcedure: orgRule(owner, write),

	// ViewService (sharing needs ROLE_MEMBER, checked in the handlers)
	c.ViewServiceListSavedSearchesProcedure: orgRule(viewer, read),
	c.ViewServiceSaveSearchProcedure:        orgRule(viewer, write),
	c.ViewServiceDeleteSavedSearchProcedure: orgRule(viewer, write),
	c.ViewServiceListDashboardsProcedure:    orgRule(viewer, read),
	c.ViewServiceGetDashboardProcedure:      orgRule(viewer, read),
	c.ViewServiceSaveDashboardProcedure:     orgRule(viewer, write),
	c.ViewServiceDeleteDashboardProcedure:   orgRule(viewer, write),

	// PrivacyService
	c.PrivacyServiceFindSubjectDataProcedure:   orgRule(admin, read),
	c.PrivacyServiceExportSubjectDataProcedure: orgRule(admin, read),
	c.PrivacyServiceDeleteSubjectDataProcedure: orgRule(admin, write),

	// MonitorService
	c.MonitorServiceListMonitorsProcedure:  orgRule(viewer, read),
	c.MonitorServiceGetMonitorProcedure:    orgRule(viewer, read),
	c.MonitorServiceCreateMonitorProcedure: orgRule(admin, write),
	c.MonitorServiceUpdateMonitorProcedure: orgRule(admin, write),
	c.MonitorServiceDeleteMonitorProcedure: orgRule(admin, write),
	c.MonitorServiceListCheckInsProcedure:  orgRule(viewer, read),

	// TraceService
	c.TraceServiceGetTraceProcedure:             orgRule(viewer, read),
	c.TraceServiceListEndpointsProcedure:        orgRule(viewer, read),
	c.TraceServiceGetEndpointProcedure:          orgRule(viewer, read),
	c.TraceServiceListEndpointRequestsProcedure: orgRule(viewer, read),

	// UptimeService
	c.UptimeServiceListUptimeChecksProcedure:     orgRule(viewer, read),
	c.UptimeServiceGetUptimeCheckProcedure:       orgRule(viewer, read),
	c.UptimeServiceCreateUptimeCheckProcedure:    orgRule(admin, write),
	c.UptimeServiceUpdateUptimeCheckProcedure:    orgRule(admin, write),
	c.UptimeServiceDeleteUptimeCheckProcedure:    orgRule(admin, write),
	c.UptimeServiceSetUptimeMaintenanceProcedure: orgRule(member, write),
	c.UptimeServiceRunUptimeCheckProcedure:       orgRule(member, write),
	c.UptimeServiceGetUptimeSeriesProcedure:      orgRule(viewer, read),
	c.UptimeServiceListUptimeOutagesProcedure:    orgRule(viewer, read),

	// OwnershipService
	c.OwnershipServiceGetOwnershipProcedure:      orgRule(viewer, read),
	c.OwnershipServiceUpdateOwnershipProcedure:   orgRule(admin, write),
	c.OwnershipServiceImportCodeownersProcedure:  orgRule(admin, write),
	c.OwnershipServiceListOwnerAliasesProcedure:  orgRule(viewer, read),
	c.OwnershipServiceSetOwnerAliasProcedure:     orgRule(admin, write),
	c.OwnershipServiceGetIssueOwnersProcedure:    orgRule(viewer, read),
	c.OwnershipServiceFindSuspectCommitProcedure: orgRule(viewer, read),
	// SymbolService
	c.SymbolServiceListArtifactBundlesProcedure:  orgRule(viewer, read),
	c.SymbolServiceDeleteArtifactBundleProcedure: orgRule(admin, write),
	c.SymbolServiceListDebugFilesProcedure:       orgRule(viewer, read),
	c.SymbolServiceDeleteDebugFileProcedure:      orgRule(admin, write),

	// ProjectService
	c.ProjectServiceListProjectsProcedure:       orgRule(viewer, read),
	c.ProjectServiceGetProjectProcedure:         orgRule(viewer, read),
	c.ProjectServiceCreateProjectProcedure:      orgRule(admin, write),
	c.ProjectServiceUpdateProjectProcedure:      orgRule(admin, write),
	c.ProjectServiceDeleteProjectProcedure:      orgRule(owner, write),
	c.ProjectServiceListApiKeysProcedure:        orgRule(viewer, read),
	c.ProjectServiceCreateApiKeyProcedure:       orgRule(admin, write),
	c.ProjectServiceUpdateApiKeyProcedure:       orgRule(admin, write),
	c.ProjectServiceRevokeApiKeyProcedure:       orgRule(admin, write),
	c.ProjectServiceGetIngestEndpointsProcedure: orgRule(viewer, read),
	c.ProjectServiceGetFilterStatsProcedure:     orgRule(viewer, read),
	c.ProjectServiceSendTestEventProcedure:      orgRule(member, write),
	c.ProjectServiceTestGroupingRulesProcedure:  orgRule(viewer, read),
	c.ProjectServiceListEnvironmentsProcedure:   orgRule(viewer, read),
	c.ProjectServiceListReleasesProcedure:       orgRule(viewer, read),
	c.ProjectServiceLinkRepositoryProcedure:     orgRule(admin, write),
	c.ProjectServiceUnlinkRepositoryProcedure:   orgRule(admin, write),

	// IssueService
	c.IssueServiceListIssuesProcedure:        orgRule(viewer, read),
	c.IssueServiceGetIssueProcedure:          orgRule(viewer, read),
	c.IssueServiceUpdateIssuesProcedure:      orgRule(member, write),
	c.IssueServiceListIssueEventsProcedure:   orgRule(viewer, read),
	c.IssueServiceGetIssueStatsProcedure:     orgRule(viewer, read),
	c.IssueServiceGetIssueTagFacetsProcedure: orgRule(viewer, read),
	c.IssueServiceListIssueActivityProcedure: orgRule(viewer, read),
	c.IssueServiceAddIssueCommentProcedure:   orgRule(member, write),
	c.IssueServiceFollowIssueProcedure:       orgRule(viewer, read),
	c.IssueServiceCreateTicketProcedure:      orgRule(member, write),
	c.IssueServiceSuggestSearchProcedure:     orgRule(viewer, read),
	c.IssueServiceDeleteIssuesProcedure:      orgRule(admin, write),
	c.IssueServiceMergeIssuesProcedure:       orgRule(member, write),
	c.IssueServiceGetQueryStatsProcedure:     orgRule(viewer, read),
	c.IssueServiceUnmergeIssueProcedure:      orgRule(member, write),

	// EventService
	c.EventServiceGetEventProcedure:    orgRule(viewer, read),
	c.EventServiceGetRawEventProcedure: orgRule(viewer, read),
	c.EventServiceDeleteEventProcedure: orgRule(admin, write),

	// FeedbackService
	c.FeedbackServiceListFeedbackProcedure: orgRule(viewer, read),

	// CustomerService
	c.CustomerServiceListCustomersProcedure:  orgRule(viewer, read),
	c.CustomerServiceGetCustomerProcedure:    orgRule(viewer, read),
	c.CustomerServiceUpdateCustomerProcedure: orgRule(member, write),

	// DashboardService
	c.DashboardServiceGetOverviewProcedure: orgRule(viewer, read),
	c.DashboardServiceWatchLiveProcedure:   orgRule(viewer, read),

	// AlertService
	c.AlertServiceListAlertRulesProcedure:         orgRule(viewer, read),
	c.AlertServiceCreateAlertRuleProcedure:        orgRule(admin, write),
	c.AlertServiceUpdateAlertRuleProcedure:        orgRule(admin, write),
	c.AlertServiceDeleteAlertRuleProcedure:        orgRule(admin, write),
	c.AlertServiceListChannelsProcedure:           orgRule(viewer, read),
	c.AlertServiceUpdateChannelProcedure:          orgRule(admin, write),
	c.AlertServiceCreateChannelProcedure:          orgRule(admin, write),
	c.AlertServiceDeleteChannelProcedure:          orgRule(admin, write),
	c.AlertServiceCreateTelegramLinkCodeProcedure: orgRule(admin, write),
	c.AlertServiceSendTestNotificationProcedure:   orgRule(admin, write),
	c.AlertServiceGetNotificationStatusProcedure:  orgRule(viewer, read),

	// IntegrationService
	c.IntegrationServiceListIntegrationsProcedure:           orgRule(viewer, read),
	c.IntegrationServiceConnectGitHubTokenProcedure:         orgRule(admin, write),
	c.IntegrationServiceStartGitHubAppInstallationProcedure: orgRule(admin, write),
	c.IntegrationServiceListRepositoriesProcedure:           orgRule(admin, read),
	c.IntegrationServiceDeleteIntegrationProcedure:          orgRule(admin, write),
	c.IntegrationServiceGetGitHubStatusProcedure:            orgRule(viewer, read),

	// AiService
	c.AiServiceStartRunProcedure:          orgRule(member, aiScope),
	c.AiServiceGetRunProcedure:            orgRule(viewer, read),
	c.AiServiceListRunsProcedure:          orgRule(viewer, read),
	c.AiServiceWatchRunProcedure:          orgRule(viewer, read),
	c.AiServiceCancelRunProcedure:         orgRule(member, aiScope),
	c.AiServiceCreateBranchProcedure:      orgRule(member, aiScope),
	c.AiServiceCreatePullRequestProcedure: orgRule(member, aiScope),
	c.AiServiceGetAiStatusProcedure:       orgRule(viewer, read),

	// UserService
	c.UserServiceUpdateProfileProcedure:                 {scope: write},
	c.UserServiceListAccessTokensProcedure:              {scope: read},
	c.UserServiceCreateAccessTokenProcedure:             {scope: write},
	c.UserServiceRevokeAccessTokenProcedure:             {scope: write},
	c.UserServiceListSessionsProcedure:                  {scope: read},
	c.UserServiceRevokeSessionProcedure:                 {scope: write},
	c.UserServiceCreateTelegramAccountLinkCodeProcedure: {scope: write},
	c.UserServiceUnlinkTelegramAccountProcedure:         {scope: write},
	// Browser sessions only (checked in the handlers).
	c.UserServiceBeginTwoFactorSetupProcedure:        {scope: write},
	c.UserServiceEnableTwoFactorProcedure:            {scope: write},
	c.UserServiceDisableTwoFactorProcedure:           {scope: write},
	c.UserServiceRegenerateRecoveryCodesProcedure:    {scope: write},
	c.UserServiceListNotificationsProcedure:          {scope: read},
	c.UserServiceMarkNotificationsReadProcedure:      {scope: read},
	c.UserServiceGetNotificationSettingsProcedure:    {scope: read},
	c.UserServiceUpdateNotificationSettingsProcedure: {scope: write},
	c.UserServiceDeleteAccountProcedure:              {scope: write},

	// AdminService
	c.AdminServiceGetInstanceInfoProcedure:        {superadmin: true, scope: read},
	c.AdminServiceListOrganizationsProcedure:      {superadmin: true, scope: read},
	c.AdminServiceUpdateOrganizationPlanProcedure: {superadmin: true, scope: write},
	c.AdminServiceListUsersProcedure:              {superadmin: true, scope: read},
	c.AdminServiceUpdateUserProcedure:             {superadmin: true, scope: write},
	c.AdminServiceDeleteUserProcedure:             {superadmin: true, scope: write},
	c.AdminServiceListInstanceAuditLogProcedure:   {superadmin: true, scope: read},
}
