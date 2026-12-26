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
	"github.com/QuantumNous/new-api/setting/agent_setting"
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
