package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type agentPhase2Fixture struct {
	db         *gorm.DB
	rootUser   *model.User
	directUser *model.User
	agentA     *model.Agent
	agentAUser *model.User
	agentB     *model.Agent
	agentBUser *model.User
	subA       *model.AgentSubUser
	subAUser   *model.User
}

func setupAgentPhase2Fixture(t *testing.T) *agentPhase2Fixture {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	oldDB := model.DB
	oldLogDB := model.LOG_DB
	oldRedis := common.RedisEnabled
	oldCfg := agent_setting.GetConfig()
	oldPassLogin := common.PasswordLoginEnabled
	oldReg := common.RegisterEnabled
	oldPassReg := common.PasswordRegisterEnabled
	oldEmailVer := common.EmailVerificationEnabled
	oldQuotaNew := common.QuotaForNewUser
	oldGenToken := constant.GenerateDefaultToken

	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	model.InitAgentDialectCols()
	common.RedisEnabled = false
	common.PasswordLoginEnabled = true
	common.RegisterEnabled = true
	common.PasswordRegisterEnabled = true
	common.EmailVerificationEnabled = false
	common.QuotaForNewUser = 500000 // Platform gives 500k bonus; agent sub-user MUST still get 0!
	constant.GenerateDefaultToken = false
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:       true,
		RootDomain:    "28.al",
		PrimaryDomain: "new.28.al",
	})
	_ = service.InvalidateAgentDomainCache(t.Context())

	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.RedisEnabled = oldRedis
		common.PasswordLoginEnabled = oldPassLogin
		common.RegisterEnabled = oldReg
		common.PasswordRegisterEnabled = oldPassReg
		common.EmailVerificationEnabled = oldEmailVer
		common.QuotaForNewUser = oldQuotaNew
		constant.GenerateDefaultToken = oldGenToken
		agent_setting.SetConfig(oldCfg)
		_ = service.InvalidateAgentDomainCache(t.Context())
	})

	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserSession{},
		&model.AuthFlow{},
		&model.UserAccessToken{},
		&model.Token{},
		&model.Log{},
		&model.AuditLog{},
		&model.TwoFA{},
		&model.PasskeyCredential{},
		&model.SystemTask{},
		&model.Agent{},
		&model.AgentSubUser{},
		&model.AgentPricingTemplate{},
		&model.AgentPriceRule{},
		&model.AgentLedger{},
		&model.AgentProfitRecord{},
		&model.AgentAuditLog{},
	))

	pwHash, err := common.HashAccountPassword("StrongPass123!")
	require.NoError(t, err)

	rootUser := &model.User{
		Username:    "root_admin",
		Password:    pwHash,
		Email:       "root@28.al",
		DisplayName: "Root",
		Role:        common.RoleRootUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "ROOT",
		AuthVersion: 1,
	}
	require.NoError(t, db.Create(rootUser).Error)

	directUser := &model.User{
		Username:    "direct_user",
		Password:    pwHash,
		Email:       "direct@28.al",
		DisplayName: "Direct",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "DIR1",
		AuthVersion: 1,
	}
	require.NoError(t, db.Create(directUser).Error)

	agentA, agentAUser, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "agent_a",
		Password:              "StrongPass123!",
		Email:                 "agenta@28.al",
		Name:                  "Alice AI",
		BrandName:             "Alice Brand",
		SubdomainPrefix:       "alice",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
		AllowedModels:         []string{"gpt-4o", "gpt-4o-mini"},
		AllowedGroups:         []string{"default", "vip"},
		AllowSelfRegister:     1,
	})
	require.NoError(t, err)
	_, _, err = model.PlatformFundAgentTx(agentA.ID, "fund", 1_000_000, "phase2-fund-agent-a", rootUser.Id, "root", "")
	require.NoError(t, err)

	agentB, agentBUser, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:              "agent_b",
		Password:              "StrongPass123!",
		Email:                 "agentb@28.al",
		Name:                  "Bob AI",
		BrandName:             "Bob Brand",
		SubdomainPrefix:       "bob",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
		AllowSelfRegister:     1,
	})
	require.NoError(t, err)

	subAUser, subA, _, err := model.CreateAgentSubUserTx(model.CreateAgentSubUserParams{
		AgentID:              agentA.ID,
		Username:             "sub_a",
		Password:             "StrongPass123!",
		Email:                "suba@alice.test",
		AllowedModels:        []string{"gpt-4o"},
		AllowedGroups:        []string{"default"},
		DailyQuotaLimit:      50000,
		TotalQuotaLimit:      200000,
		InitialTransferQuota: 100000,
		IdempotencyKey:       "phase2-init-sub-a",
		OperatorUserID:       agentAUser.Id,
		OperatorRole:         "agent",
	})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	return &agentPhase2Fixture{
		db:         db,
		rootUser:   rootUser,
		directUser: directUser,
		agentA:     agentA,
		agentAUser: agentAUser,
		agentB:     agentB,
		agentBUser: agentBUser,
		subA:       subA,
		subAUser:   subAUser,
	}
}

func TestAgentLoginIsolationMatrixAndAntiEnumeration(t *testing.T) {
	f := setupAgentPhase2Fixture(t)

	engine := gin.New()
	engine.Use(middleware.AgentDomainResolver())
	engine.POST("/api/user/login", Login)

	doLogin := func(host, username, password string) *httptest.ResponseRecorder {
		body, _ := common.Marshal(map[string]string{"username": username, "password": password})
		req := httptest.NewRequest(http.MethodPost, "/api/user/login", bytes.NewReader(body))
		req.Host = host
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}

	// Capture baseline invalid-password response body for byte-for-byte anti-enumeration check.
	wrongPwResp := doLogin("new.28.al", f.directUser.Username, "WrongPassword!")
	require.Equal(t, http.StatusOK, wrongPwResp.Code)
	require.Contains(t, wrongPwResp.Body.String(), service.AgentLoginErrorMessage)

	matrix := []struct {
		name     string
		username string
		host     string
		allow    bool
	}{
		{"root on primary", f.rootUser.Username, "new.28.al", true},
		{"root on alice", f.rootUser.Username, "alice.28.al", false},
		{"root on bob", f.rootUser.Username, "bob.28.al", false},

		{"direct on primary", f.directUser.Username, "new.28.al", true},
		{"direct on alice", f.directUser.Username, "alice.28.al", false},
		{"direct on bob", f.directUser.Username, "bob.28.al", false},

		{"agentA on primary", f.agentAUser.Username, "new.28.al", true},
		{"agentA on alice", f.agentAUser.Username, "alice.28.al", true},
		{"agentA on bob", f.agentAUser.Username, "bob.28.al", false},

		{"subA on primary", f.subAUser.Username, "new.28.al", false},
		{"subA on alice", f.subAUser.Username, "alice.28.al", true},
		{"subA on bob", f.subAUser.Username, "bob.28.al", false},
	}

	for _, tc := range matrix {
		t.Run(tc.name, func(t *testing.T) {
			rec := doLogin(tc.host, tc.username, "StrongPass123!")
			var resp struct {
				Success bool   `json:"success"`
				Message string `json:"message"`
			}
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
			assert.Equal(t, tc.allow, resp.Success)
			if !tc.allow {
				// Anti-enumeration: denied domain login must be byte-for-byte identical to wrong password!
				assert.Equal(t, wrongPwResp.Body.String(), rec.Body.String())
			}
		})
	}
}

func TestAgentCrossSubdomainSessionAndRefreshReplayBlocked(t *testing.T) {
	f := setupAgentPhase2Fixture(t)

	engine := gin.New()
	engine.Use(middleware.AgentDomainResolver())
	engine.GET("/api/user/self", middleware.UserAuth(), GetSelf)
	engine.POST("/api/user/auth/refresh", RefreshAuth)

	bundle, err := service.CreateLoginSession(f.subAUser.Id, "password", "127.0.0.1", "test-ua")
	require.NoError(t, err)

	// Access on own subdomain alice.28.al succeeds.
	reqOk := httptest.NewRequest(http.MethodGet, "/api/user/self", nil)
	reqOk.Host = "alice.28.al"
	reqOk.Header.Set("Authorization", "Bearer "+bundle.AccessToken)
	recOk := httptest.NewRecorder()
	engine.ServeHTTP(recOk, reqOk)
	require.Equal(t, http.StatusOK, recOk.Code)
	assert.Contains(t, recOk.Body.String(), `"is_sub_user":true`)

	// Replay JWT on primary domain new.28.al is rejected.
	reqPrimary := httptest.NewRequest(http.MethodGet, "/api/user/self", nil)
	reqPrimary.Host = "new.28.al"
	reqPrimary.Header.Set("Authorization", "Bearer "+bundle.AccessToken)
	recPrimary := httptest.NewRecorder()
	engine.ServeHTTP(recPrimary, reqPrimary)
	assert.Equal(t, http.StatusUnauthorized, recPrimary.Code)

	// Replay JWT on bob.28.al is rejected.
	reqBob := httptest.NewRequest(http.MethodGet, "/api/user/self", nil)
	reqBob.Host = "bob.28.al"
	reqBob.Header.Set("Authorization", "Bearer "+bundle.AccessToken)
	recBob := httptest.NewRecorder()
	engine.ServeHTTP(recBob, reqBob)
	assert.Equal(t, http.StatusUnauthorized, recBob.Code)

	// Replay Refresh cookie on bob.28.al is rejected and revokes the session.
	reqRefresh := httptest.NewRequest(http.MethodPost, "/api/user/auth/refresh", nil)
	reqRefresh.Host = "bob.28.al"
	reqRefresh.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: bundle.RefreshToken})
	recRefresh := httptest.NewRecorder()
	engine.ServeHTTP(recRefresh, reqRefresh)
	assert.Equal(t, http.StatusUnauthorized, recRefresh.Code)

	// Resetting password via agent revokes all active sessions.
	bundle2, err := service.CreateLoginSession(f.subAUser.Id, "password", "127.0.0.1", "test-ua")
	require.NoError(t, err)
	require.NoError(t, model.ResetAgentSubUserPassword(f.agentA.ID, f.subAUser.Id, "NewStrongPass999!"))

	reqAfterReset := httptest.NewRequest(http.MethodGet, "/api/user/self", nil)
	reqAfterReset.Host = "alice.28.al"
	reqAfterReset.Header.Set("Authorization", "Bearer "+bundle2.AccessToken)
	recAfterReset := httptest.NewRecorder()
	engine.ServeHTTP(recAfterReset, reqAfterReset)
	assert.Equal(t, http.StatusUnauthorized, recAfterReset.Code)
}

func TestAgentSubdomainSelfRegisterZeroBonusAndTamperImmunity(t *testing.T) {
	f := setupAgentPhase2Fixture(t)

	engine := gin.New()
	engine.Use(middleware.AgentDomainResolver())
	engine.POST("/api/user/register", Register)

	// Attacker tries to spoof aff_code, inviter_id, group, and role=100 on alice.28.al.
	payload := map[string]any{
		"username":   "self_reg_user",
		"password":   "StrongPass123!",
		"aff_code":   "ROOT",
		"inviter_id": f.rootUser.Id,
		"group":      "vip",
		"role":       common.RoleRootUser,
	}
	raw, _ := common.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/api/user/register", bytes.NewReader(raw))
	req.Host = "alice.28.al"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"success":true`)

	var created model.User
	require.NoError(t, f.db.Where("username = ?", "self_reg_user").First(&created).Error)
	assert.Equal(t, common.RoleCommonUser, created.Role, "role tampering must be ignored")
	assert.Equal(t, 0, created.Quota, "zero platform signup bonus must be enforced even when QuotaForNewUser > 0")
	assert.Equal(t, 0, created.InviterId, "inviter_id tampering must be ignored")
	assert.Equal(t, "default", created.Group, "group tampering must be ignored")

	sub, err := model.GetAgentSubUserByUserID(created.Id)
	require.NoError(t, err)
	assert.Equal(t, f.agentA.ID, sub.AgentID, "must bind authoritatively to Host agent")
	assert.Equal(t, model.AgentSubUserSourceSelfRegister, sub.Source)
}

func TestAgentSubUserRelayGuardsAndPlatformFundingBlock(t *testing.T) {
	f := setupAgentPhase2Fixture(t)

	// 1. Sub-user blocked from platform funding endpoints.
	fundingEngine := gin.New()
	fundingEngine.POST("/api/user/topup", func(c *gin.Context) {
		c.Set("id", f.subAUser.Id)
		c.Next()
	}, middleware.RejectAgentSubUserPlatformFunding(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})

	reqTopup := httptest.NewRequest(http.MethodPost, "/api/user/topup", nil)
	recTopup := httptest.NewRecorder()
	fundingEngine.ServeHTTP(recTopup, reqTopup)
	assert.Equal(t, http.StatusForbidden, recTopup.Code)

	// Direct user is NOT blocked from platform funding.
	directEngine := gin.New()
	directEngine.POST("/api/user/topup", func(c *gin.Context) {
		c.Set("id", f.directUser.Id)
		c.Next()
	}, middleware.RejectAgentSubUserPlatformFunding(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})
	recDirectTopup := httptest.NewRecorder()
	directEngine.ServeHTTP(recDirectTopup, httptest.NewRequest(http.MethodPost, "/api/user/topup", nil))
	assert.Equal(t, http.StatusOK, recDirectTopup.Code)

	// 2. Sub-user API Host isolation (Spec #5) + model/group/daily/total guards.
	runTokenAndLimitCheck := func(host, group, modelName string) int {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Request.Host = host
		c.Set("id", f.subAUser.Id)
		common.SetContextKey(c, constant.ContextKeyUsingGroup, group)
		common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		if !middleware.CheckAgentTokenAccess(c, f.subAUser.Id) {
			return rec.Code
		}
		if !middleware.CheckAgentRelayLimits(c, modelName) {
			return rec.Code
		}
		return http.StatusOK
	}

	// Default: primary new.28.al allowed, own subdomain alice.28.al allowed, other agent bob.28.al forbidden (403).
	assert.Equal(t, http.StatusOK, runTokenAndLimitCheck("alice.28.al", "default", "gpt-4o"))
	assert.Equal(t, http.StatusOK, runTokenAndLimitCheck("new.28.al", "default", "gpt-4o"))
	assert.Equal(t, http.StatusForbidden, runTokenAndLimitCheck("bob.28.al", "default", "gpt-4o"))

	// Disallowed model & group rejected.
	assert.Equal(t, http.StatusForbidden, runTokenAndLimitCheck("alice.28.al", "default", "gpt-4o-mini"))
	assert.Equal(t, http.StatusForbidden, runTokenAndLimitCheck("alice.28.al", "vip", "gpt-4o"))

	// Enable enforce_api_host_isolation=1 on agentA -> primary new.28.al/v1/* now returns 403!
	one := 1
	_, _, err := model.UpdateAgentTx(f.agentA.ID, model.UpdateAgentParams{EnforceAPIHostIsolation: &one})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())
	assert.Equal(t, http.StatusForbidden, runTokenAndLimitCheck("new.28.al", "default", "gpt-4o"))
	assert.Equal(t, http.StatusOK, runTokenAndLimitCheck("alice.28.al", "default", "gpt-4o"))

	// Daily quota limit (50000) reached -> 429.
	require.NoError(t, f.db.Create(&model.AgentProfitRecord{
		SourceEventKey:     "test-daily-hit",
		AgentID:            f.agentA.ID,
		SubUserID:          f.subAUser.Id,
		ModelName:          "gpt-4o",
		UpstreamGroupRatio: "1.000000",
		WholesaleRatio:     "0.800000",
		RetailRatio:        "1.000000",
		RetailQuota:        50000,
		WholesaleQuota:     40000,
		ProfitQuota:        10000,
		Status:             model.AgentProfitStatusPending,
		CreatedAt:          common.GetTimestamp(),
		UpdatedAt:          common.GetTimestamp(),
	}).Error)
	assert.Equal(t, http.StatusTooManyRequests, runTokenAndLimitCheck("alice.28.al", "default", "gpt-4o"))

	// Increase daily limit, hit total quota limit (200000) -> 403.
	highDaily := int64(500000)
	_, _, err = model.UpdateAgentSubUserTx(f.agentA.ID, f.subAUser.Id, model.UpdateAgentSubUserParams{DailyQuotaLimit: &highDaily})
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", f.subAUser.Id).Update("used_quota", 200000).Error)
	assert.Equal(t, http.StatusForbidden, runTokenAndLimitCheck("alice.28.al", "default", "gpt-4o"))
}

func TestAgentPasswordResetDomainIsolation(t *testing.T) {
	f := setupAgentPhase2Fixture(t)

	// Sub-user domain check for email worker: valid on alice.28.al, invalid on new.28.al & bob.28.al.
	aliceCtx := service.ResolveAgentHost("alice.28.al")
	bobCtx := service.ResolveAgentHost("bob.28.al")
	primaryCtx := service.ResolveAgentHost("new.28.al")

	assert.NoError(t, service.ValidateAgentDomainForContext(aliceCtx, f.subAUser.Id, f.subAUser.Role))
	assert.Error(t, service.ValidateAgentDomainForContext(primaryCtx, f.subAUser.Id, f.subAUser.Role))
	assert.Error(t, service.ValidateAgentDomainForContext(bobCtx, f.subAUser.Id, f.subAUser.Role))

	brand, baseURL := service.ResolveEmailBrandAndBaseURL(aliceCtx, "New API", "https://new.28.al")
	assert.Equal(t, "Alice Brand", brand)
	assert.Equal(t, "https://alice.28.al", baseURL)

	// Cross-domain ResetPassword attempt on primary must fail with generic invalid link error without consuming code.
	common.RegisterVerificationCodeWithKey(f.subAUser.Email, "RESETTOKEN1234", common.PasswordResetPurpose)
	engine := gin.New()
	engine.Use(middleware.AgentDomainResolver())
	engine.POST("/api/user/reset", ResetPassword)

	body, _ := common.Marshal(PasswordResetRequest{Email: f.subAUser.Email, Token: "RESETTOKEN1234"})
	reqWrong := httptest.NewRequest(http.MethodPost, "/api/user/reset", bytes.NewReader(body))
	reqWrong.Host = "new.28.al"
	reqWrong.Header.Set("Content-Type", "application/json")
	recWrong := httptest.NewRecorder()
	engine.ServeHTTP(recWrong, reqWrong)
	assert.Contains(t, recWrong.Body.String(), "Password reset link is invalid or has expired")

	// Same token succeeds on alice.28.al!
	reqOk := httptest.NewRequest(http.MethodPost, "/api/user/reset", bytes.NewReader(body))
	reqOk.Host = "alice.28.al"
	reqOk.Header.Set("Content-Type", "application/json")
	recOk := httptest.NewRecorder()
	engine.ServeHTTP(recOk, reqOk)
	assert.Contains(t, recOk.Body.String(), `"success":true`)
}

func TestAgent2FACompletionCrossSubdomainBlockedAndIDORPrevented(t *testing.T) {
	f := setupAgentPhase2Fixture(t)

	// 1. Cross-subdomain 2FA completion replay blocked and revokes the issued session.
	bundle, err := service.CreateLoginSession(f.subAUser.Id, "2fa", "127.0.0.1", "test-ua")
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/login/2fa", nil)
	c.Request.Host = "bob.28.al"
	completeVerifiedLoginResponse(c, bundle, "2fa", nil)
	assert.Contains(t, rec.Body.String(), service.AgentLoginErrorMessage)

	// Session must have been revoked so replaying the access token on alice.28.al also fails.
	identity, err := service.ParseAccessToken(bundle.AccessToken)
	require.NoError(t, err)
	_, _, err = service.ValidateLoginSession(identity)
	assert.Error(t, err)

	// 2. IDOR protection: Agent B cannot transfer/recall/reset password of Agent A's sub-user.
	_, _, err = service.TransferAgentSubUserQuota(f.agentB.ID, f.subAUser.Id, "transfer", 100, "idor-transfer-01", f.agentBUser.Id, "")
	assert.ErrorIs(t, err, model.ErrAgentSubUserNotFound)
	_, _, err = service.TransferAgentSubUserQuota(f.agentB.ID, f.subAUser.Id, "recall", 100, "idor-recall-0001", f.agentBUser.Id, "")
	assert.ErrorIs(t, err, model.ErrAgentSubUserNotFound)
	err = model.ResetAgentSubUserPassword(f.agentB.ID, f.subAUser.Id, "TamperedPass123!")
	assert.ErrorIs(t, err, model.ErrAgentSubUserNotFound)
}

// Regression tests for P0-2 (empty intersection Fail-Close), P0-3 (Responses WS), P0-4 (Playground), P2-4 (Remix).
func TestAgentEmptyIntersectionFailCloseAndPlaygroundResponsesGuards(t *testing.T) {
	f := setupAgentPhase2Fixture(t)

	// P0-2: Admin tightens agentA allowed_models to ["claude-3"] while subA has ["gpt-4o"] -> empty intersection!
	tightModels := []string{"claude-3"}
	tightGroups := []string{"vip"}
	tightDefaultGroup := "vip"
	_, _, err := model.UpdateAgentTx(f.agentA.ID, model.UpdateAgentParams{
		AllowedModels:       &tightModels,
		AllowedGroups:       &tightGroups,
		DefaultSubUserGroup: &tightDefaultGroup,
	})
	require.NoError(t, err)

	// Empty intersection MUST deny ALL models & groups (Fail-Close, NEVER unrestricted!).
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request.Host = "alice.28.al"
	c.Set("id", f.subAUser.Id)
	common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
	checkErr := service.CheckAgentRelayAccess(c, "o3-pro")
	require.NotNil(t, checkErr)
	assert.Equal(t, http.StatusForbidden, checkErr.StatusCode)

	filteredModels := service.FilterModelsForAgentContext(c, f.subAUser.Id, []string{"gpt-4o", "claude-3", "o3-pro"})
	assert.Empty(t, filteredModels, "empty intersection must filter out all models")
	filteredGroups := service.FilterGroupsForAgentContext(c, f.subAUser.Id, []string{"default", "vip"})
	assert.Empty(t, filteredGroups, "empty intersection must filter out all groups")

	// P0-4: Suspended agent on primary domain (Playground path without TokenAuth) is denied.
	suspended := model.AgentStatusSuspended
	_, _, err = model.UpdateAgentTx(f.agentA.ID, model.UpdateAgentParams{Status: &suspended})
	require.NoError(t, err)
	pgRec := httptest.NewRecorder()
	pgCtx, _ := gin.CreateTestContext(pgRec)
	pgCtx.Request = httptest.NewRequest(http.MethodPost, "/pg/chat/completions", nil)
	pgCtx.Request.Host = "new.28.al"
	pgCtx.Set("id", f.agentAUser.Id)
	pgErr := service.CheckAgentRelayAccess(pgCtx, "claude-3")
	require.NotNil(t, pgErr)
	assert.Equal(t, http.StatusForbidden, pgErr.StatusCode)
	assert.Equal(t, "AGENT_SUSPENDED", pgErr.Code)

	// P0-4: Re-activate agentA and verify Playground group override to disallowed group is rejected.
	active := model.AgentStatusActive
	origModels := []string{"gpt-4o"}
	origGroups := []string{"default"}
	origDefaultGroup := "default"
	_, _, err = model.UpdateAgentTx(f.agentA.ID, model.UpdateAgentParams{
		Status: &active, AllowedModels: &origModels, AllowedGroups: &origGroups, DefaultSubUserGroup: &origDefaultGroup,
	})
	require.NoError(t, err)
	pgSubRec := httptest.NewRecorder()
	pgSubCtx, _ := gin.CreateTestContext(pgSubRec)
	pgSubCtx.Request = httptest.NewRequest(http.MethodPost, "/pg/chat/completions", nil)
	pgSubCtx.Request.Host = "alice.28.al"
	pgSubCtx.Set("id", f.subAUser.Id)
	common.SetContextKey(pgSubCtx, constant.ContextKeyUsingGroup, "vip")
	assert.False(t, middleware.CheckAgentRelayGroup(pgSubCtx))
	assert.Equal(t, http.StatusForbidden, pgSubRec.Code)
}

// Regression test for P0-5 (agent self blocked from platform funding/subscriptions) & P1-8 (DeleteSelf/DeleteUser blocked).
func TestAgentClosedFundingAndDeleteGuards(t *testing.T) {
	f := setupAgentPhase2Fixture(t)
	require.NoError(t, f.db.AutoMigrate(&model.TopUp{}, &model.UserSubscription{}))

	// P0-5: BOTH agent self AND sub-user are blocked from platform funding endpoints.
	for _, uid := range []int{f.agentAUser.Id, f.subAUser.Id} {
		engine := gin.New()
		engine.POST("/api/user/checkin", func(c *gin.Context) {
			c.Set("id", uid)
			c.Next()
		}, middleware.RejectAgentOrSubUserPlatformFunding(), func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"success": true})
		})
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/user/checkin", nil))
		assert.Equal(t, http.StatusForbidden, rec.Code, "user %d must be blocked from platform funding", uid)
	}

	// AdminCompleteTopUp succeeds for both agent and sub-user pending orders and writes ledger entries (Diff == 0).
	require.NoError(t, f.db.Create(&model.TopUp{
		UserId:          f.agentAUser.Id,
		Amount:          10,
		Money:           10,
		TradeNo:         "AGENT-TOPUP-1",
		PaymentMethod:   "alipay",
		PaymentProvider: model.PaymentProviderEpay,
		Status:          common.TopUpStatusPending,
	}).Error)
	require.NoError(t, f.db.Create(&model.TopUp{
		UserId:          f.subAUser.Id,
		Amount:          5,
		Money:           5,
		TradeNo:         "SUB-TOPUP-1",
		PaymentMethod:   "alipay",
		PaymentProvider: model.PaymentProviderEpay,
		Status:          common.TopUpStatusPending,
	}).Error)
	for _, tradeNo := range []string{"AGENT-TOPUP-1", "SUB-TOPUP-1"} {
		topupRec := httptest.NewRecorder()
		topupCtx, _ := gin.CreateTestContext(topupRec)
		body, _ := common.Marshal(AdminCompleteTopupRequest{TradeNo: tradeNo})
		topupCtx.Request = httptest.NewRequest(http.MethodPost, "/api/user/topup/complete", bytes.NewReader(body))
		topupCtx.Request.Header.Set("Content-Type", "application/json")
		AdminCompleteTopUp(topupCtx)
		require.Equal(t, http.StatusOK, topupRec.Code)
		assert.Contains(t, topupRec.Body.String(), `"success":true`)
	}
	rep, err := service.ReconcileAgent(f.agentA.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(10*common.QuotaPerUnit), rep.AgentOnlineFunded)
	assert.Equal(t, int64(5*common.QuotaPerUnit), rep.SubUsersOnlineTopUp)
	assert.Equal(t, int64(0), rep.Diff)
	assert.True(t, rep.Balanced)

	// P1-8: DeleteUser rejects deleting an agent or sub-user.
	delRec := httptest.NewRecorder()
	delCtx, _ := gin.CreateTestContext(delRec)
	delCtx.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", f.agentAUser.Id)}}
	delCtx.Set("role", common.RoleRootUser)
	DeleteUser(delCtx)
	assert.Contains(t, delRec.Body.String(), "Agent and sub-user accounts cannot be deleted directly")
}

// Regression test for P0-8: strict HTML allowlist sanitization on footer_html & length limits.
func TestAgentFooterHTMLSanitizationAndSiteConfigValidation(t *testing.T) {
	malicious := `<p>Hello <strong>World</strong></p><script>alert(1)</script><style>body{display:none}</style><iframe src="https://evil.tld" style="position:fixed;inset:0"></iframe><svg onload="alert(2)"></svg><a href="javascript:alert(3)">bad</a><a href="https://good.example/terms" onclick="evil()">Terms</a>`
	sanitized, err := service.SanitizeAgentFooterHTML(malicious)
	require.NoError(t, err)
	assert.NotContains(t, sanitized, "<script")
	assert.NotContains(t, sanitized, "alert(1)")
	assert.NotContains(t, sanitized, "<style")
	assert.NotContains(t, sanitized, "display:none")
	assert.NotContains(t, sanitized, "<iframe")
	assert.NotContains(t, sanitized, "<svg")
	assert.NotContains(t, sanitized, "javascript:")
	assert.NotContains(t, sanitized, "onclick")
	assert.Contains(t, sanitized, `<p>Hello <strong>World</strong></p>`)
	assert.Contains(t, sanitized, `<a href="https://good.example/terms" rel="noopener noreferrer">Terms</a>`)

	// Exceeding max lengths must be rejected.
	_, err = service.SanitizeAgentFooterHTML(string(bytes.Repeat([]byte("a"), 2049)))
	assert.Error(t, err)
	_, err = service.ValidateAgentBrandName(string(bytes.Repeat([]byte("b"), 65)))
	assert.Error(t, err)
	_, err = service.ValidateAgentContactInfo(string(bytes.Repeat([]byte("c"), 256)))
	assert.Error(t, err)
}

// Regression test for P1-4 (/api/ratio_config, /api/user/groups, tiered_expr projection), P1-5 (TryUserAuth & TokenAuthReadOnly), P2-5 (SendEmailVerification).
func TestAgentSubdomainInfoIsolationAndReadOnlyAuthGuards(t *testing.T) {
	f := setupAgentPhase2Fixture(t)

	// P1-4: /api/ratio_config returns 403 on agent subdomain.
	ratioRec := httptest.NewRecorder()
	ratioCtx, _ := gin.CreateTestContext(ratioRec)
	ratioCtx.Request = httptest.NewRequest(http.MethodGet, "/api/ratio_config", nil)
	ratioCtx.Request.Host = "alice.28.al"
	GetRatioConfig(ratioCtx)
	assert.Equal(t, http.StatusForbidden, ratioRec.Code)

	// P1-4: ApplyAgentPricingDisplay strips raw platform BillingExpr and projects base-tier retail-scaled pricing.
	pricingCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	pricingCtx.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
	pricingCtx.Request.Host = "alice.28.al"
	pricingCtx.Set("id", f.subAUser.Id)
	projected, _, _ := service.ApplyAgentPricingDisplay(pricingCtx, []model.Pricing{
		{
			ModelName:   "gpt-4o",
			EnableGroup: []string{"default"},
			BillingMode: "tiered_expr",
			BillingExpr: `len <= 200000 ? tier("standard", p * 2 + c * 8) : tier("long_context", p * 6 + c * 18)`,
		},
		{
			ModelName:   "unauthorized-model",
			EnableGroup: []string{"default"},
			ModelRatio:  5.0,
		},
	}, map[string]float64{"default": 1.0, "vip": 2.0}, map[string]string{"default": "Default", "vip": "VIP"})
	require.Len(t, projected, 1)
	assert.Equal(t, "gpt-4o", projected[0].ModelName)
	assert.Empty(t, projected[0].BillingExpr, "raw platform BillingExpr must never leak")
	assert.Empty(t, projected[0].BillingMode)
	// Base tier (Len=1000 <= 200000): input=$2/M => base ModelRatio=1.0, scaled by rEff=0.8 (wholesale 0.8 * default markup 1.0) => 0.8;
	// CompletionRatio = 8 / 2 = 4.0 (long_context tier at Len=1_000_000 would yield ModelRatio=2.4 and CompletionRatio=3.0).
	assert.InDelta(t, 0.8, projected[0].ModelRatio, 1e-6)
	assert.InDelta(t, 4.0, projected[0].CompletionRatio, 1e-6)

	// P1-5: TokenAuthReadOnly blocks cross-agent subdomain access.
	roRec := httptest.NewRecorder()
	roCtx, _ := gin.CreateTestContext(roRec)
	roCtx.Request = httptest.NewRequest(http.MethodGet, "/api/usage/token/", nil)
	roCtx.Request.Host = "bob.28.al"
	assert.False(t, middleware.CheckAgentTokenReadOnlyAccess(roCtx, f.subAUser.Id))
	assert.Equal(t, http.StatusForbidden, roRec.Code)

	// P1-5: TryUserAuth degrades cross-subdomain JWT to anonymous.
	bundle, err := service.CreateLoginSession(f.subAUser.Id, "password", "127.0.0.1", "test-ua")
	require.NoError(t, err)
	tryEngine := gin.New()
	tryEngine.Use(middleware.AgentDomainResolver(), middleware.TryUserAuth())
	tryEngine.GET("/api/pricing", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"uid": c.GetInt("id")})
	})
	tryReq := httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
	tryReq.Host = "bob.28.al"
	tryReq.Header.Set("Authorization", "Bearer "+bundle.AccessToken)
	tryRec := httptest.NewRecorder()
	tryEngine.ServeHTTP(tryRec, tryReq)
	assert.Contains(t, tryRec.Body.String(), `"uid":0`, "cross-subdomain JWT in TryUserAuth must be treated as anonymous")

	// P2-5: SendEmailVerification respects agent AllowSelfRegister=0.
	zero := 0
	_, _, err = model.UpdateAgentTx(f.agentA.ID, model.UpdateAgentParams{AllowSelfRegister: &zero})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())
	oldEmailVer := common.EmailVerificationEnabled
	common.EmailVerificationEnabled = true
	t.Cleanup(func() { common.EmailVerificationEnabled = oldEmailVer })
	verRec := httptest.NewRecorder()
	verCtx, _ := gin.CreateTestContext(verRec)
	verCtx.Request = httptest.NewRequest(http.MethodGet, "/api/verification?email=new@test.com", nil)
	verCtx.Request.Host = "alice.28.al"
	SendEmailVerification(verCtx)
	assert.Contains(t, verRec.Body.String(), "New user registration has been disabled by administrator")
}

func TestAgentOnlineTopUpPricingRoutingGuardsAndSwitch(t *testing.T) {
	f := setupAgentPhase2Fixture(t)
	require.NoError(t, f.db.AutoMigrate(&model.TopUp{}, &model.UserSubscription{}))

	// Save & restore global payment settings
	oldServerAddr := system_setting.ServerAddress
	oldPrice := operation_setting.Price
	oldMinTopUp := operation_setting.MinTopUp
	oldPayAddr := operation_setting.PayAddress
	oldEpayId := operation_setting.EpayId
	oldEpayKey := operation_setting.EpayKey
	oldPayMethods := operation_setting.PayMethods
	oldTopUpLink := common.TopUpLink
	oldStripeUnit := setting.StripeUnitPrice
	oldStripeMin := setting.StripeMinTopUp
	oldStripePromo := setting.StripePromotionCodesEnabled
	oldCreemKey := setting.CreemApiKey
	oldCreemProducts := setting.CreemProducts
	oldWaffoUnit := setting.WaffoUnitPrice
	oldWaffoMin := setting.WaffoMinTopUp
	oldWaffoReturn := setting.WaffoReturnUrl
	oldPancakeUnit := setting.WaffoPancakeUnitPrice
	oldPancakeMin := setting.WaffoPancakeMinTopUp
	oldPaymentSetting := *operation_setting.GetPaymentSetting()
	oldGroupRatioJSON := common.TopupGroupRatio2JSONString()
	t.Cleanup(func() {
		system_setting.ServerAddress = oldServerAddr
		operation_setting.Price = oldPrice
		operation_setting.MinTopUp = oldMinTopUp
		operation_setting.PayAddress = oldPayAddr
		operation_setting.EpayId = oldEpayId
		operation_setting.EpayKey = oldEpayKey
		operation_setting.PayMethods = oldPayMethods
		common.TopUpLink = oldTopUpLink
		setting.StripeUnitPrice = oldStripeUnit
		setting.StripeMinTopUp = oldStripeMin
		setting.StripePromotionCodesEnabled = oldStripePromo
		setting.CreemApiKey = oldCreemKey
		setting.CreemProducts = oldCreemProducts
		setting.WaffoUnitPrice = oldWaffoUnit
		setting.WaffoMinTopUp = oldWaffoMin
		setting.WaffoReturnUrl = oldWaffoReturn
		setting.WaffoPancakeUnitPrice = oldPancakeUnit
		setting.WaffoPancakeMinTopUp = oldPancakeMin
		*operation_setting.GetPaymentSetting() = oldPaymentSetting
		_ = common.UpdateTopupGroupRatioByJSONString(oldGroupRatioJSON)
	})

	system_setting.ServerAddress = "https://new.28.al"
	operation_setting.Price = 1
	operation_setting.MinTopUp = 1
	operation_setting.PayAddress = "https://pay.example.com"
	operation_setting.EpayId = "1001"
	operation_setting.EpayKey = "test-epay-secret"
	operation_setting.PayMethods = []map[string]string{{"name": "Alipay", "type": "alipay"}}
	common.TopUpLink = "https://shop.example.com"
	setting.StripeUnitPrice = 1
	setting.StripeMinTopUp = 1
	setting.StripePromotionCodesEnabled = true
	setting.CreemApiKey = "creem_test_key"
	setting.CreemProducts = `[{"productId":"prod_bundle","name":"Discount Pack","price":80,"currency":"USD","quota":50000000}]`
	setting.WaffoUnitPrice = 1
	setting.WaffoMinTopUp = 1
	setting.WaffoReturnUrl = "https://new.28.al/custom-waffo-return"
	setting.WaffoPancakeUnitPrice = 1
	setting.WaffoPancakeMinTopUp = 1
	operation_setting.GetPaymentSetting().AmountDiscount = map[int]float64{100: 0.85}
	operation_setting.GetPaymentSetting().ComplianceConfirmed = true
	operation_setting.GetPaymentSetting().ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":1,"vip":0.9,"svip":0.8}`))

	// Place directUser, agentAUser, and subAUser all in "svip" (0.8 group ratio) to prove zero-arbitrage parity.
	require.NoError(t, f.db.Model(&model.User{}).Where("id IN ?", []int{f.directUser.Id, f.agentAUser.Id, f.subAUser.Id}).Update("group", "svip").Error)

	// 1. GET /api/user/topup/info parity
	callTopUpInfo := func(uid int) map[string]any {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/user/topup/info", nil)
		c.Set("id", uid)
		GetTopUpInfo(c)
		require.Equal(t, http.StatusOK, rec.Code)
		var resp struct {
			Success bool           `json:"success"`
			Data    map[string]any `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		require.True(t, resp.Success)
		return resp.Data
	}

	directInfo := callTopUpInfo(f.directUser.Id)
	assert.Equal(t, true, directInfo["enable_redemption"])
	assert.Equal(t, true, directInfo["enable_creem_topup"])
	assert.NotEmpty(t, directInfo["discount"])
	assert.Equal(t, "https://shop.example.com", directInfo["topup_link"])

	for _, uid := range []int{f.agentAUser.Id, f.subAUser.Id} {
		info := callTopUpInfo(uid)
		assert.Equal(t, false, info["enable_redemption"])
		assert.Equal(t, false, info["enable_creem_topup"], "P0-1: Creem must be disabled for agents and sub-users")
		assert.Equal(t, "[]", info["creem_products"], "P0-1: Creem products must be stripped for agents and sub-users")
		assert.Empty(t, info["discount"], "discount must be stripped for agent/sub-user")
		assert.Empty(t, info["topup_link"])
	}

	// P2-4: applyAgentTopUpInfoOverrides fails closed if DB lookup errors.
	closedSQLDB, err := gorm.Open(sqlite.Open("file:closed_topup_info?mode=memory"), &gorm.Config{})
	require.NoError(t, err)
	rawClosed, err := closedSQLDB.DB()
	require.NoError(t, err)
	require.NoError(t, rawClosed.Close())
	savedDB := model.DB
	model.DB = closedSQLDB
	failClosedData := gin.H{
		"discount":           map[int]float64{100: 0.85},
		"enable_redemption":  true,
		"enable_creem_topup": true,
		"creem_products":     setting.CreemProducts,
		"topup_link":         "https://shop.example.com",
	}
	applyAgentTopUpInfoOverrides(f.directUser.Id, failClosedData)
	model.DB = savedDB
	assert.Empty(t, failClosedData["discount"])
	assert.Equal(t, false, failClosedData["enable_redemption"])
	assert.Equal(t, false, failClosedData["enable_creem_topup"])
	assert.Equal(t, "[]", failClosedData["creem_products"])
	assert.Empty(t, failClosedData["topup_link"])

	// 2. Payment quoting endpoints force TopupGroupRatio=1.0 & AmountDiscount=1.0 for agents & sub-users.
	quoteJSON := func(handler gin.HandlerFunc, uid int, host string, body string) string {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/quote", bytes.NewBufferString(body))
		c.Request.Host = host
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("id", uid)
		handler(c)
		require.Equal(t, http.StatusOK, rec.Code)
		var resp struct {
			Message string `json:"message"`
			Data    string `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		require.Equal(t, "success", resp.Message, "body=%s", rec.Body.String())
		return resp.Data
	}

	// Direct svip user: 100 * 1.0 * 0.8 * 0.85 = 68.00
	assert.Equal(t, "68.00", quoteJSON(RequestAmount, f.directUser.Id, "new.28.al", `{"amount":100}`))
	assert.Equal(t, "68.00", quoteJSON(RequestStripeAmount, f.directUser.Id, "new.28.al", `{"amount":100}`))
	assert.Equal(t, "68.00", quoteJSON(RequestWaffoAmount, f.directUser.Id, "new.28.al", `{"amount":100}`))
	assert.Equal(t, "68.00", quoteJSON(RequestWaffoPancakeAmount, f.directUser.Id, "new.28.al", `{"amount":100}`))

	// Agent & Sub-user in svip: forced 1.0 ratio & 1.0 discount => 100.00 across ALL gateways!
	for _, tc := range []struct {
		uid  int
		host string
	}{
		{f.agentAUser.Id, "new.28.al"},
		{f.agentAUser.Id, "alice.28.al"},
		{f.subAUser.Id, "alice.28.al"},
	} {
		assert.Equal(t, "100.00", quoteJSON(RequestAmount, tc.uid, tc.host, `{"amount":100}`))
		assert.Equal(t, "100.00", quoteJSON(RequestStripeAmount, tc.uid, tc.host, `{"amount":100}`))
		assert.Equal(t, "100.00", quoteJSON(RequestWaffoAmount, tc.uid, tc.host, `{"amount":100}`))
		assert.Equal(t, "100.00", quoteJSON(RequestWaffoPancakeAmount, tc.uid, tc.host, `{"amount":100}`))
	}
	assert.True(t, getStripeCreditedQuotaWithOptions(100, "svip", true).Equal(decimal.NewFromInt(100).Mul(decimal.NewFromFloat(common.QuotaPerUnit))))

	// 3. Epay RequestEpay on agent subdomain: charges 100.00, return_url -> alice.28.al/wallet, notify_url -> new.28.al
	epayRec := httptest.NewRecorder()
	epayCtx, _ := gin.CreateTestContext(epayRec)
	epayCtx.Request = httptest.NewRequest(http.MethodPost, "/api/user/pay", bytes.NewBufferString(`{"amount":100,"payment_method":"alipay"}`))
	epayCtx.Request.Host = "alice.28.al"
	epayCtx.Request.Header.Set("Content-Type", "application/json")
	epayCtx.Set("id", f.subAUser.Id)
	RequestEpay(epayCtx)
	require.Equal(t, http.StatusOK, epayRec.Code)
	var epayResp struct {
		Message string            `json:"message"`
		Data    map[string]string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(epayRec.Body.Bytes(), &epayResp))
	require.Equal(t, "success", epayResp.Message, "body=%s", epayRec.Body.String())
	assert.Equal(t, "100.00", epayResp.Data["money"])
	assert.Equal(t, "https://alice.28.al/wallet", epayResp.Data["return_url"])
	assert.Equal(t, "https://new.28.al/api/user/epay/notify", epayResp.Data["notify_url"])

	// 4. paymentReturnPathForRequest subdomain routing & anti-Host-Header-injection
	for _, tc := range []struct {
		host   string
		suffix string
		want   string
	}{
		{"alice.28.al", "/wallet", "https://alice.28.al/wallet"},
		{"alice.28.al:443", "/wallet?show_history=true", "https://alice.28.al/wallet?show_history=true"},
		{"new.28.al", "/wallet", "https://new.28.al/wallet"},
		{"evil.com", "/wallet", "https://new.28.al/wallet"},
		{"unknown-sub.28.al", "/wallet", "https://new.28.al/wallet"},
		{"a.b.28.al", "/wallet", "https://new.28.al/wallet"},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/api/user/pay", nil)
		c.Request.Host = tc.host
		assert.Equal(t, tc.want, paymentReturnPathForRequest(c, tc.suffix), "host=%s", tc.host)
	}

	// Stripe redirect-injection defense on agent subdomain: malicious client success_url/cancel_url overwritten
	stripeReq := &StripePayRequest{
		Amount:        10,
		PaymentMethod: model.PaymentMethodStripe,
		SuccessURL:    "https://evil.example/phish",
		CancelURL:     "https://evil.example/cancel",
	}
	setting.StripeApiSecret = "" // stop right before hitting live Stripe API after URL rewrite
	stripeRec := httptest.NewRecorder()
	stripeCtx, _ := gin.CreateTestContext(stripeRec)
	stripeCtx.Request = httptest.NewRequest(http.MethodPost, "/api/user/stripe/pay", nil)
	stripeCtx.Request.Host = "alice.28.al"
	stripeCtx.Set("id", f.subAUser.Id)
	stripeAdaptor.RequestPay(stripeCtx, stripeReq)
	assert.Equal(t, "https://alice.28.al/wallet", stripeReq.SuccessURL)
	assert.Equal(t, "https://alice.28.al/wallet", stripeReq.CancelURL)

	// P1-1: Stripe AllowPromotionCodes must be disabled when forceBaseRate is true, even if globally enabled.
	agentStripeParams := buildStripeTopUpSessionParams(10, "https://alice.28.al/wallet", "https://alice.28.al/wallet", true)
	require.NotNil(t, agentStripeParams.AllowPromotionCodes)
	assert.False(t, *agentStripeParams.AllowPromotionCodes, "P1-1: Stripe promo codes must be disabled for agents and sub-users")
	directStripeParams := buildStripeTopUpSessionParams(10, "", "", false)
	require.NotNil(t, directStripeParams.AllowPromotionCodes)
	assert.True(t, *directStripeParams.AllowPromotionCodes, "Direct platform users retain global StripePromotionCodesEnabled")

	// P2-1: Waffo checkout AppName uses verified agent subdomain BrandName instead of primary SystemName.
	waffoSubCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	waffoSubCtx.Request = httptest.NewRequest(http.MethodPost, "/api/user/waffo/pay", nil)
	waffoSubCtx.Request.Host = "alice.28.al"
	waffoGoods := buildWaffoTopUpGoodsInfoForRequest(waffoSubCtx, 50)
	assert.Equal(t, f.agentA.BrandName, waffoGoods.AppName)

	// P0-1: Creem payment endpoint stays behind RejectAgentOrSubUserPlatformFunding (403 for both agent and sub-user).

	// 5. AllowAgentOrSubUserOnlineTopUp middleware matrix + non-online funding still blocked
	checkOnlineGuard := func(uid int, host string) int {
		engine := gin.New()
		engine.POST("/online", func(c *gin.Context) {
			c.Set("id", uid)
			c.Next()
		}, middleware.AllowAgentOrSubUserOnlineTopUp(), func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"ok": true})
		})
		req := httptest.NewRequest(http.MethodPost, "/online", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec.Code
	}

	assert.Equal(t, http.StatusOK, checkOnlineGuard(f.directUser.Id, "new.28.al"))
	assert.Equal(t, http.StatusOK, checkOnlineGuard(f.agentAUser.Id, "new.28.al"))
	assert.Equal(t, http.StatusOK, checkOnlineGuard(f.agentAUser.Id, "alice.28.al"))
	assert.Equal(t, http.StatusForbidden, checkOnlineGuard(f.agentAUser.Id, "bob.28.al"))
	assert.Equal(t, http.StatusOK, checkOnlineGuard(f.subAUser.Id, "alice.28.al"))
	assert.Equal(t, http.StatusForbidden, checkOnlineGuard(f.subAUser.Id, "new.28.al"))
	assert.Equal(t, http.StatusForbidden, checkOnlineGuard(f.subAUser.Id, "bob.28.al"))

	// Admin toggles allow_sub_online_topup false -> true via AdminUpdateAgent (audit + cache + enforcement)
	updateAllow := func(allow bool) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", f.agentA.ID)}}
		c.Set("id", f.rootUser.Id)
		c.Set("username", f.rootUser.Username)
		c.Set("role", common.RoleRootUser)
		body, _ := common.Marshal(map[string]any{"allow_sub_online_topup": allow})
		c.Request = httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", f.agentA.ID), bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		AdminUpdateAgent(c)
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), fmt.Sprintf(`"allow_sub_online_topup":%t`, allow))
	}

	updateAllow(false)
	assert.Equal(t, http.StatusForbidden, checkOnlineGuard(f.subAUser.Id, "alice.28.al"))
	// Agent self-topup remains allowed even when sub-user online top-up is off!
	assert.Equal(t, http.StatusOK, checkOnlineGuard(f.agentAUser.Id, "new.28.al"))
	assert.Equal(t, false, service.BuildSelfAgentInfo(f.subAUser.Id)["allow_sub_online_topup"])

	// Verify audit log recorded allow_sub_online_topup change
	var latestAudit model.AgentAuditLog
	require.NoError(t, f.db.Where("agent_id = ? AND action = ?", f.agentA.ID, "agent.update").Order("id desc").First(&latestAudit).Error)
	assert.Contains(t, latestAudit.BeforeJSON, `"allow_sub_online_topup":true`)
	assert.Contains(t, latestAudit.AfterJSON, `"allow_sub_online_topup":false`)

	updateAllow(true)
	assert.Equal(t, http.StatusOK, checkOnlineGuard(f.subAUser.Id, "alice.28.al"))
	assert.Equal(t, true, service.BuildSelfAgentInfo(f.subAUser.Id)["allow_sub_online_topup"])

	// Suspended agent is blocked from self online top-up AND blocks sub-user online top-up
	suspended := model.AgentStatusSuspended
	_, _, err = model.UpdateAgentTx(f.agentA.ID, model.UpdateAgentParams{Status: &suspended})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())
	assert.Equal(t, http.StatusForbidden, checkOnlineGuard(f.agentAUser.Id, "new.28.al"))
	assert.Equal(t, http.StatusForbidden, checkOnlineGuard(f.subAUser.Id, "alice.28.al"))

	// Re-activate agent and verify recall anti-cashout HTTP 400 error mapping
	active := model.AgentStatusActive
	_, _, err = model.UpdateAgentTx(f.agentA.ID, model.UpdateAgentParams{Status: &active})
	require.NoError(t, err)
	_ = service.InvalidateAgentDomainCache(t.Context())

	require.NoError(t, f.db.Create(&model.TopUp{
		UserId:          f.subAUser.Id,
		Amount:          20,
		Money:           20,
		TradeNo:         "SUB-ONLINE-RECALL-GUARD",
		PaymentMethod:   "alipay",
		PaymentProvider: model.PaymentProviderEpay,
		Status:          common.TopUpStatusPending,
	}).Error)
	_, err = model.RechargeEpay("SUB-ONLINE-RECALL-GUARD", "alipay", "127.0.0.1")
	require.NoError(t, err)

	recallRec := httptest.NewRecorder()
	recallEngine := gin.New()
	recallEngine.POST("/api/agent/sub-users/:user_id/recall", func(c *gin.Context) {
		c.Set("id", f.agentAUser.Id)
		c.Set("username", f.agentAUser.Username)
		c.Next()
	}, middleware.AgentAuth(false), AgentRecallFromSubUser)
	// f.subAUser received 100,000 initial transfer + 10,000,000 online top-up = 10,100,000 total;
	// recalling 200,000 exceeds net transferred (100,000) and MUST be rejected with HTTP 400.
	recallBody, _ := common.Marshal(agentTransferQuotaRequest{
		Amount:         200000,
		IdempotencyKey: "recall-over-cap-0001",
		Remark:         "attempt cashout",
	})
	recallReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/agent/sub-users/%d/recall", f.subAUser.Id), bytes.NewReader(recallBody))
	recallReq.Header.Set("Content-Type", "application/json")
	recallEngine.ServeHTTP(recallRec, recallReq)
	assert.Equal(t, http.StatusBadRequest, recallRec.Code)
	assert.Contains(t, recallRec.Body.String(), "Recall amount exceeds net quota transferred by agent")

	// Non-online funding + Creem routes (redemption, checkin, aff_transfer, subscriptions, creem) remain strictly 403
	for _, uid := range []int{f.agentAUser.Id, f.subAUser.Id} {
		for _, route := range []string{"/api/user/topup", "/api/user/creem/pay", "/api/user/checkin", "/api/user/aff_transfer", "/api/subscription/epay/pay"} {
			eng := gin.New()
			eng.POST(route, func(c *gin.Context) {
				c.Set("id", uid)
				c.Next()
			}, middleware.RejectAgentOrSubUserPlatformFunding(), func(c *gin.Context) {
				c.JSON(http.StatusOK, gin.H{"ok": true})
			})
			rec := httptest.NewRecorder()
			eng.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, route, nil))
			assert.Equal(t, http.StatusForbidden, rec.Code, "uid=%d route=%s", uid, route)
		}
	}
}

func TestAgentUATBackendFixesRegressions(t *testing.T) {
	f := setupAgentPhase2Fixture(t)
	require.NoError(t, f.db.AutoMigrate(&model.TopUp{}))

	engine := gin.New()
	engine.POST("/api/admin/agents", func(c *gin.Context) {
		c.Set("id", f.rootUser.Id)
		c.Set("username", f.rootUser.Username)
		c.Set("role", common.RoleRootUser)
		AdminCreateAgent(c)
	})
	engine.PUT("/api/admin/agents/:id", func(c *gin.Context) {
		c.Set("id", f.rootUser.Id)
		c.Set("username", f.rootUser.Username)
		c.Set("role", common.RoleRootUser)
		AdminUpdateAgent(c)
	})

	// 1. P0-1 & P1-2a: AdminCreateAgent rejects "0", "0.0000001", ">100", and default_sub_user_group outside allowed_groups with HTTP 400.
	createBadCases := []struct {
		name        string
		payload     map[string]any
		wantMessage string
	}{
		{
			name: "explicit zero wholesale ratio",
			payload: map[string]any{
				"username":                "bad_zero_ag",
				"password":                "StrongPass123!",
				"name":                    "Zero Ratio",
				"subdomain_prefix":        "badzero",
				"default_wholesale_ratio": "0",
			},
			wantMessage: "Wholesale ratio must be between 0.000001 and 100",
		},
		{
			name: "sub-precision 0.0000001 wholesale ratio",
			payload: map[string]any{
				"username":                "bad_tiny_ag",
				"password":                "StrongPass123!",
				"name":                    "Tiny Ratio",
				"subdomain_prefix":        "badtiny",
				"default_wholesale_ratio": "0.0000001",
			},
			wantMessage: "Wholesale ratio must be between 0.000001 and 100",
		},
		{
			name: "default_sub_user_group outside allowed_groups",
			payload: map[string]any{
				"username":                "bad_group_ag",
				"password":                "StrongPass123!",
				"name":                    "Bad Group",
				"subdomain_prefix":        "badgrp",
				"default_wholesale_ratio": "0.8",
				"allowed_groups":          []string{"vip"},
				"default_sub_user_group":  "default",
			},
			wantMessage: "Default sub-user group must be included in allowed groups",
		},
	}
	for _, tc := range createBadCases {
		t.Run("create/"+tc.name, func(t *testing.T) {
			raw, _ := common.Marshal(tc.payload)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/admin/agents", bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			engine.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Contains(t, rec.Body.String(), tc.wantMessage)
		})
	}

	// 2. P0-1 & P1-2a: AdminUpdateAgent rejects "0", "0.0000001", and default_sub_user_group outside allowed_groups with HTTP 400.
	updateBadCases := []struct {
		name        string
		payload     map[string]any
		wantMessage string
	}{
		{
			name:        "explicit zero wholesale ratio",
			payload:     map[string]any{"default_wholesale_ratio": "0"},
			wantMessage: "Wholesale ratio must be between 0.000001 and 100",
		},
		{
			name:        "sub-precision 0.0000001 wholesale ratio",
			payload:     map[string]any{"default_wholesale_ratio": "0.0000001"},
			wantMessage: "Wholesale ratio must be between 0.000001 and 100",
		},
		{
			name: "default_sub_user_group outside allowed_groups",
			payload: map[string]any{
				"allowed_groups":         []string{"vip"},
				"default_sub_user_group": "default",
			},
			wantMessage: "Default sub-user group must be included in allowed groups",
		},
	}
	for _, tc := range updateBadCases {
		t.Run("update/"+tc.name, func(t *testing.T) {
			raw, _ := common.Marshal(tc.payload)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/admin/agents/%d", f.agentA.ID), bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			engine.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Contains(t, rec.Body.String(), tc.wantMessage)
		})
	}

	// Model layer directly enforces the same bounds when DefaultWholesaleRatioExplicit is true.
	_, _, err := model.CreateAgentTx(model.CreateAgentParams{
		Username:                      "direct_zero_ag",
		Password:                      "StrongPass123!",
		Name:                          "Direct Zero",
		SubdomainPrefix:               "dirzero",
		DefaultWholesaleRatio:         decimal.Zero,
		DefaultWholesaleRatioExplicit: true,
	})
	var valErr *model.AgentValidationError
	require.ErrorAs(t, err, &valErr)

	// 3. P1-8: ListAgentLedgers batch-populates sub_username (zero N+1) and ListAgentAuditLogs fills empty actor_username.
	ledgers, totalLedgers, err := model.ListAgentLedgers(f.agentA.ID, model.AgentLedgerFilter{}, 0, 20)
	require.NoError(t, err)
	require.GreaterOrEqual(t, totalLedgers, int64(2))
	foundSubLedger := false
	for _, row := range ledgers {
		if row.SubUserID == f.subAUser.Id {
			foundSubLedger = true
			assert.Equal(t, f.subAUser.Username, row.SubUsername)
		}
	}
	assert.True(t, foundSubLedger, "expected sub-user ledger row with sub_username populated")

	require.NoError(t, f.db.Create(&model.AgentAuditLog{
		AgentID:       f.agentA.ID,
		ActorUserID:   f.rootUser.Id,
		ActorUsername: "",
		ActorRole:     "root",
		Action:        "agent.update",
		TargetType:    "agent",
		TargetID:      fmt.Sprintf("%d", f.agentA.ID),
		CreatedAt:     common.GetTimestamp(),
	}).Error)
	auditRows, _, err := model.ListAgentAuditLogs(model.AgentAuditFilter{AgentID: f.agentA.ID}, 0, 10)
	require.NoError(t, err)
	require.NotEmpty(t, auditRows)
	assert.Equal(t, f.rootUser.Username, auditRows[0].ActorUsername)

	// 4. P2-5: Active agent primary-domain RequestEpay returns /wallet; regular direct user preserves /usage-logs.
	oldServerAddr := system_setting.ServerAddress
	oldPayAddr := operation_setting.PayAddress
	oldEpayID := operation_setting.EpayId
	oldEpayKey := operation_setting.EpayKey
	oldPrice := operation_setting.Price
	oldMinTopUp := operation_setting.MinTopUp
	oldPayMethods := operation_setting.PayMethods
	system_setting.ServerAddress = "https://new.28.al"
	operation_setting.PayAddress = "https://epay.example.test"
	operation_setting.EpayId = "1001"
	operation_setting.EpayKey = "test-epay-secret"
	operation_setting.Price = 1.0
	operation_setting.MinTopUp = 1
	operation_setting.PayMethods = []map[string]string{{"type": "alipay", "name": "Alipay"}}
	t.Cleanup(func() {
		system_setting.ServerAddress = oldServerAddr
		operation_setting.PayAddress = oldPayAddr
		operation_setting.EpayId = oldEpayID
		operation_setting.EpayKey = oldEpayKey
		operation_setting.Price = oldPrice
		operation_setting.MinTopUp = oldMinTopUp
		operation_setting.PayMethods = oldPayMethods
	})

	epayReturnURLForUser := func(uid int) string {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		body, _ := common.Marshal(EpayRequest{Amount: 10, PaymentMethod: "alipay"})
		c.Request = httptest.NewRequest(http.MethodPost, "/api/user/pay", bytes.NewReader(body))
		c.Request.Host = "new.28.al"
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("id", uid)
		service.SetAgentDomainContext(c, service.ResolveAgentHost("new.28.al"))
		RequestEpay(c)
		require.Equal(t, http.StatusOK, rec.Code)
		var resp struct {
			Message string            `json:"message"`
			Data    map[string]string `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		require.Equal(t, "success", resp.Message)
		return resp.Data["return_url"]
	}

	assert.Equal(t, "https://new.28.al/wallet", epayReturnURLForUser(f.agentAUser.Id))
	assert.Equal(t, "https://new.28.al/usage-logs", epayReturnURLForUser(f.directUser.Id))
}
