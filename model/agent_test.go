package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func setupAgentTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	oldDB := DB
	oldRedis := common.RedisEnabled
	DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	t.Cleanup(func() {
		DB = oldDB
		common.RedisEnabled = oldRedis
	})

	require.NoError(t, db.AutoMigrate(&User{}, &UserSession{}, &SystemTask{}))
	require.NoError(t, migrateAgentTables())
	return db
}

func TestAgentMigrationIdempotency(t *testing.T) {
	db := setupAgentTestDB(t)
	// Running migration a second time must succeed cleanly and preserve tables.
	require.NoError(t, migrateAgentTables())

	tables := []string{
		"agents",
		"agent_sub_users",
		"agent_pricing_templates",
		"agent_price_rules",
		"agent_ledger",
		"agent_profit_records",
		"agent_audit_logs",
		"agent_applications",
	}
	for _, tbl := range tables {
		assert.True(t, db.Migrator().HasTable(tbl), "table %s must exist", tbl)
	}
}

func TestAgentReservedPrefixesAndValidation(t *testing.T) {
	prev := agent_setting.GetConfig()
	t.Cleanup(func() { agent_setting.SetConfig(prev) })

	agent_setting.SetConfig(agent_setting.Config{
		Enabled:             true,
		RootDomain:          "28.al",
		PrimaryDomain:       "new.28.al",
		EnvReservedPrefixes: []string{"site1", "Site2", "legacy-portal"},
	})

	cases := []struct {
		prefix  string
		wantErr error
	}{
		{"alice", nil},
		{"Alice-AI01", nil},
		{"ab", agent_setting.ErrInvalidSubdomainPrefix},
		{"123456", agent_setting.ErrInvalidSubdomainPrefix},
		{"bad--name", agent_setting.ErrInvalidSubdomainPrefix},
		{"-badstart", agent_setting.ErrInvalidSubdomainPrefix},
		{"new", agent_setting.ErrReservedSubdomainPrefix},
		{"api", agent_setting.ErrReservedSubdomainPrefix},
		{"admin", agent_setting.ErrReservedSubdomainPrefix},
		{"site1", agent_setting.ErrReservedSubdomainPrefix},
		{"site2", agent_setting.ErrReservedSubdomainPrefix},
		{"legacy-portal", agent_setting.ErrReservedSubdomainPrefix},
	}
	for _, tc := range cases {
		_, err := agent_setting.ValidateSubdomainPrefix(tc.prefix)
		if tc.wantErr == nil {
			assert.NoError(t, err, tc.prefix)
		} else {
			assert.ErrorIs(t, err, tc.wantErr, tc.prefix)
		}
	}
}

func TestPlatformFundAgentIdempotencyAndConcurrency(t *testing.T) {
	setupAgentTestDB(t)
	prev := agent_setting.GetConfig()
	t.Cleanup(func() { agent_setting.SetConfig(prev) })
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:       true,
		RootDomain:    "28.al",
		PrimaryDomain: "new.28.al",
	})

	agent, agentUser, err := CreateAgentTx(CreateAgentParams{
		Username:              "agent_fund_test",
		Password:              "StrongPass123!",
		Name:                  "Alice Agent",
		SubdomainPrefix:       "alice",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
		OperatorUserID:        1,
		OperatorRole:          "root",
	})
	require.NoError(t, err)
	require.Equal(t, int64(0), int64(agentUser.Quota))

	// First fund succeeds.
	l1, replayed, err := PlatformFundAgentTx(agent.ID, "fund", 100000, "idem-fund-0001", 1, "root", "initial")
	require.NoError(t, err)
	assert.False(t, replayed)
	assert.Equal(t, int64(0), l1.AgentQuotaBefore)
	assert.Equal(t, int64(100000), l1.AgentQuotaAfter)

	// Replaying the same idempotency_key returns the same ledger without double crediting.
	l2, replayed, err := PlatformFundAgentTx(agent.ID, "fund", 100000, "idem-fund-0001", 1, "root", "initial")
	require.NoError(t, err)
	assert.True(t, replayed)
	assert.Equal(t, l1.ID, l2.ID)

	// Reusing the same idempotency_key with a different amount fails with conflict.
	_, _, err = PlatformFundAgentTx(agent.ID, "fund", 200000, "idem-fund-0001", 1, "root", "tampered")
	assert.ErrorIs(t, err, ErrAgentIdempotencyConflict)

	// Deducting more than available fails cleanly.
	_, _, err = PlatformFundAgentTx(agent.ID, "deduct", 150000, "idem-deduct-over", 1, "root", "too much")
	assert.ErrorIs(t, err, ErrAgentInsufficientBalance)

	// Concurrent distinct funds and deducts stay completely consistent.
	const workers = 20
	var wg sync.WaitGroup
	var fundCount atomic.Int64
	var deductCount atomic.Int64
	for i := range workers {
		wg.Go(func() {
			if i%2 == 0 {
				if _, rep, err := PlatformFundAgentTx(agent.ID, "fund", 10000, fmt.Sprintf("conc-fund-%04d", i), 1, "root", ""); err == nil && !rep {
					fundCount.Add(1)
				}
			} else {
				if _, rep, err := PlatformFundAgentTx(agent.ID, "deduct", 5000, fmt.Sprintf("conc-deduct-%04d", i), 1, "root", ""); err == nil && !rep {
					deductCount.Add(1)
				}
			}
		})
	}
	wg.Wait()

	var refreshed User
	require.NoError(t, DB.Where("id = ?", agent.UserID).First(&refreshed).Error)
	expected := int64(100000) + fundCount.Load()*10000 - deductCount.Load()*5000
	assert.Equal(t, expected, int64(refreshed.Quota))
	assert.Equal(t, int64(10), fundCount.Load())
	assert.Equal(t, int64(10), deductCount.Load())
}

// Regression test for P0-1 & P1-7: concurrent same idempotency_key credits exactly once,
// and cross-agent duplicate idempotency_key rolls back wallet mutation cleanly with 409 conflict.
func TestPlatformFundAndTransferIdempotencyRaceRollback(t *testing.T) {
	setupAgentTestDB(t)
	prev := agent_setting.GetConfig()
	t.Cleanup(func() { agent_setting.SetConfig(prev) })
	agent_setting.SetConfig(agent_setting.Config{Enabled: true, RootDomain: "28.al", PrimaryDomain: "new.28.al"})

	agentA, _, err := CreateAgentTx(CreateAgentParams{
		Username: "race_agent_a", Password: "StrongPass123!", Name: "Agent A", SubdomainPrefix: "racea",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
	})
	require.NoError(t, err)
	agentB, _, err := CreateAgentTx(CreateAgentParams{
		Username: "race_agent_b", Password: "StrongPass123!", Name: "Agent B", SubdomainPrefix: "raceb",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
	})
	require.NoError(t, err)

	// 1. 10 concurrent retries of the exact same idempotency_key on agentA -> credited ONCE.
	var wg sync.WaitGroup
	var freshHits atomic.Int64
	for range 10 {
		wg.Go(func() {
			_, rep, err := PlatformFundAgentTx(agentA.ID, "fund", 50000, "same-key-race-01", 1, "root", "")
			if err == nil && !rep {
				freshHits.Add(1)
			}
		})
	}
	wg.Wait()
	assert.Equal(t, int64(1), freshHits.Load())
	qA, err := GetUserQuota(agentA.UserID, true)
	require.NoError(t, err)
	assert.Equal(t, 50000, qA, "must credit exactly once, never double")

	// 2. Reusing same key on agentB must return ErrAgentIdempotencyConflict AND leave agentB quota untouched (0).
	_, _, err = PlatformFundAgentTx(agentB.ID, "fund", 50000, "same-key-race-01", 1, "root", "")
	assert.ErrorIs(t, err, ErrAgentIdempotencyConflict)
	qB, err := GetUserQuota(agentB.UserID, true)
	require.NoError(t, err)
	assert.Equal(t, 0, qB, "failed conflict must roll back agentB wallet update completely")

	// 3. TransferAgentSubUserQuotaTx conflict with existing idempotency key returns ErrAgentIdempotencyConflict (not 500) and rolls back.
	subA, _, _, err := CreateAgentSubUserTx(CreateAgentSubUserParams{
		AgentID: agentA.ID, Username: "race_sub_a", Password: "StrongPass123!",
	})
	require.NoError(t, err)
	_, _, err = TransferAgentSubUserQuotaTx(agentA.ID, subA.Id, "transfer", 10000, "same-key-race-01", agentA.UserID, "")
	assert.ErrorIs(t, err, ErrAgentIdempotencyConflict)
	qSubA, _ := GetUserQuota(subA.Id, true)
	assert.Equal(t, 0, qSubA)

	// 4. CreateAgentSubUserTx with colliding IdempotencyKey rolls back cleanly and returns ErrAgentIdempotencyConflict.
	_, _, _, err = CreateAgentSubUserTx(CreateAgentSubUserParams{
		AgentID: agentA.ID, Username: "race_sub_b", Password: "StrongPass123!",
		InitialTransferQuota: 10000, IdempotencyKey: "same-key-race-01",
	})
	assert.ErrorIs(t, err, ErrAgentIdempotencyConflict)
	var cnt int64
	require.NoError(t, DB.Model(&User{}).Where("username = ?", "race_sub_b").Count(&cnt).Error)
	assert.Equal(t, int64(0), cnt, "sub-user creation must roll back on idempotency conflict")
}

// Regression test for P0-2 (subset enforcement), P0-5/P1-8 (CreateAgentTx guards), and P2-5 (disable revokes sessions).
func TestAgentCreationGuardsSubsetWhitelistAndDisableRevokesSessions(t *testing.T) {
	db := setupAgentTestDB(t)
	require.NoError(t, db.AutoMigrate(&UserSubscription{}, &TopUp{}, &SubscriptionOrder{}))
	prev := agent_setting.GetConfig()
	t.Cleanup(func() { agent_setting.SetConfig(prev) })
	agent_setting.SetConfig(agent_setting.Config{Enabled: true, RootDomain: "28.al", PrimaryDomain: "new.28.al"})

	// P1-8: reject negative-quota user.
	negUser := &User{Username: "neg_user", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: -100, AffCode: "NEG1", AuthVersion: 1}
	require.NoError(t, db.Create(negUser).Error)
	_, _, err := CreateAgentTx(CreateAgentParams{UserID: negUser.Id, Name: "Neg", SubdomainPrefix: "negag"})
	assert.ErrorIs(t, err, ErrAgentUserNegativeQuota)

	// P0-5: reject user with active subscription.
	subUser := &User{Username: "active_sub_u", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 100, AffCode: "SUB1", AuthVersion: 1}
	require.NoError(t, db.Create(subUser).Error)
	require.NoError(t, db.Create(&UserSubscription{UserId: subUser.Id, PlanId: 1, Status: "active", EndTime: common.GetTimestamp() + 3600}).Error)
	_, _, err = CreateAgentTx(CreateAgentParams{UserID: subUser.Id, Name: "Sub", SubdomainPrefix: "subag"})
	assert.ErrorIs(t, err, ErrAgentUserHasActiveSubscription)

	// P0-5: reject user with active in-window pending top-up order.
	nowGuard := common.GetTimestamp()
	topUser := &User{Username: "pending_top_u", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 100, AffCode: "TOP1", AuthVersion: 1}
	require.NoError(t, db.Create(topUser).Error)
	require.NoError(t, db.Create(&TopUp{UserId: topUser.Id, TradeNo: "PEND-001", PaymentProvider: PaymentProviderEpay, CreateTime: nowGuard, Status: common.TopUpStatusPending}).Error)
	_, _, err = CreateAgentTx(CreateAgentParams{UserID: topUser.Id, Name: "Top", SubdomainPrefix: "topag"})
	assert.ErrorIs(t, err, ErrAgentUserHasPendingTopUp)

	// P0-5: reject user with active in-window pending subscription order.
	subOrderUser := &User{Username: "pending_sub_order_u", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 100, AffCode: "SO1", AuthVersion: 1}
	require.NoError(t, db.Create(subOrderUser).Error)
	require.NoError(t, db.Create(&SubscriptionOrder{UserId: subOrderUser.Id, PlanId: 1, TradeNo: "SUB-PEND-001", PaymentProvider: PaymentProviderStripe, CreateTime: nowGuard, Status: common.TopUpStatusPending}).Error)
	_, _, err = CreateAgentTx(CreateAgentParams{UserID: subOrderUser.Id, Name: "SubOrd", SubdomainPrefix: "subordag"})
	assert.ErrorIs(t, err, ErrAgentUserHasPendingSubscriptionOrder)

	// P0-2: sub-user allowed models/groups must be subset of agent whitelist.
	agent, agentUser, err := CreateAgentTx(CreateAgentParams{
		Username: "subset_agent", Password: "StrongPass123!", Name: "Subset", SubdomainPrefix: "subset",
		AllowedModels: []string{"gpt-4o-mini"}, AllowedGroups: []string{"cheap"}, DefaultSubUserGroup: "cheap",
	})
	require.NoError(t, err)
	_, _, _, err = CreateAgentSubUserTx(CreateAgentSubUserParams{
		AgentID: agent.ID, Username: "bad_sub_model", Password: "StrongPass123!",
		AllowedModels: []string{"o3-pro"},
	})
	assert.ErrorIs(t, err, ErrAgentSubUserWhitelistExceedsAgent)

	goodSub, _, _, err := CreateAgentSubUserTx(CreateAgentSubUserParams{
		AgentID: agent.ID, Username: "good_sub", Password: "StrongPass123!",
		AllowedModels: []string{"gpt-4o-mini"}, AllowedGroups: []string{"cheap"},
	})
	require.NoError(t, err)
	badGroups := []string{"vip"}
	_, _, err = UpdateAgentSubUserTx(agent.ID, goodSub.Id, UpdateAgentSubUserParams{AllowedGroups: &badGroups})
	assert.ErrorIs(t, err, ErrAgentSubUserWhitelistExceedsAgent)

	// P2-5: disabling agent revokes active sessions of BOTH agent and sub-user.
	now := common.GetTimestamp()
	require.NoError(t, db.Create(&UserSession{SID: "sid-agent", UserID: agentUser.Id, UserAuthVersion: 1, Version: 1, RefreshHash: "h1", Status: UserSessionStatusActive, ExpiresAt: now + 3600, CreatedAt: now}).Error)
	require.NoError(t, db.Create(&UserSession{SID: "sid-sub", UserID: goodSub.Id, UserAuthVersion: 1, Version: 1, RefreshHash: "h2", Status: UserSessionStatusActive, ExpiresAt: now + 3600, CreatedAt: now}).Error)

	disabled := AgentStatusDisabled
	_, _, err = UpdateAgentTx(agent.ID, UpdateAgentParams{Status: &disabled})
	require.NoError(t, err)

	var activeSessions int64
	require.NoError(t, db.Model(&UserSession{}).Where("user_id IN ? AND status = ?", []int{agentUser.Id, goodSub.Id}, UserSessionStatusActive).Count(&activeSessions).Error)
	assert.Equal(t, int64(0), activeSessions, "disabling agent must revoke both agent and sub-user active sessions")
}

func TestPortalConfigJSONScanValueAndLegacyMigration(t *testing.T) {
	// Value() must always return string (never []byte) for PostgreSQL simple protocol compatibility.
	var empty PortalConfigJSON
	val, err := empty.Value()
	require.NoError(t, err)
	valStr, ok := val.(string)
	require.True(t, ok, "PortalConfigJSON.Value must return string, got %T", val)
	assert.Contains(t, valStr, `"home_mode":"default_branded"`)

	// Scan() handles nil, empty string, []byte, and string payloads.
	scanCases := []struct {
		name       string
		input      any
		wantPreset string
		wantHome   string
		wantShowRk bool
	}{
		{"nil", nil, "default", "default_branded", false},
		{"empty_string", "", "default", "default_branded", false},
		{"whitespace_bytes", []byte("   "), "default", "default_branded", false},
		{
			"partial_string",
			`{"theme":{"preset":"rose-garden"},"navigation":{"show_rankings":true}}`,
			"rose-garden",
			"default_branded",
			true,
		},
		{
			"full_bytes",
			[]byte(`{"version":1,"theme":{"preset":"lavender-dream","primary_color":"#7c3aed","default_color_mode":"dark","radius":"lg"},"content":{"home_mode":"structured"},"navigation":{"show_home":false,"show_rankings":false,"sidebar_preset":"image_focus","hidden_sidebar_modules":["chat"]}}`),
			"lavender-dream",
			"structured",
			false,
		},
	}
	for _, tc := range scanCases {
		t.Run(tc.name, func(t *testing.T) {
			var p PortalConfigJSON
			require.NoError(t, p.Scan(tc.input))
			cfg := AgentPortalConfig(p)
			assert.Equal(t, AgentPortalConfigVersion, cfg.Version)
			assert.Equal(t, tc.wantPreset, cfg.Theme.Preset)
			assert.Equal(t, tc.wantHome, cfg.Content.HomeMode)
			assert.Equal(t, tc.wantShowRk, cfg.Navigation.EffectiveShowRankings())
		})
	}

	// Simulate upgrading a legacy agents table created by the previous release (without portal_config),
	// then run AutoMigrate twice and verify idempotency (alters_on_pass2 == 0) and existing row compatibility.
	type legacyAgent struct {
		ID                      int64          `gorm:"primaryKey"`
		UserID                  int            `gorm:"not null;uniqueIndex:uk_agents_user_id"`
		Code                    string         `gorm:"type:varchar(32);not null;uniqueIndex:uk_agents_code"`
		Name                    string         `gorm:"type:varchar(64);not null"`
		Status                  int            `gorm:"not null;default:1;index:idx_agents_status"`
		SubdomainPrefix         string         `gorm:"type:varchar(32);not null;uniqueIndex:uk_agents_subdomain_prefix"`
		BrandName               string         `gorm:"type:varchar(64);not null;default:''"`
		LogoURL                 string         `gorm:"type:varchar(512);not null;default:''"`
		FooterHTML              string         `gorm:"type:text"`
		ContactInfo             string         `gorm:"type:varchar(255);not null;default:''"`
		DefaultWholesaleRatio   DecimalString  `gorm:"type:decimal(18,6);not null;default:1.000000"`
		AllowedModels           StringListJSON `gorm:"type:text"`
		AllowedGroups           StringListJSON `gorm:"type:text"`
		DefaultSubUserGroup     string         `gorm:"type:varchar(64);not null;default:'default'"`
		DefaultTemplateID       int64          `gorm:"not null;default:0"`
		AllowSelfRegister       int            `gorm:"not null;default:1"`
		EnforceAPIHostIsolation int            `gorm:"not null;default:0"`
		RegisterWelcomeQuota    int64          `gorm:"type:bigint;not null;default:0"`
		MaxSubUsers             int            `gorm:"not null;default:500"`
		InitialWalletQuota      int64          `gorm:"type:bigint;not null;default:0"`
		InitialUsedQuota        int64          `gorm:"type:bigint;not null;default:0"`
		Remark                  string         `gorm:"type:varchar(255);not null;default:''"`
		CreatedAt               int64          `gorm:"type:bigint;not null;index"`
		UpdatedAt               int64          `gorm:"type:bigint;not null"`
	}

	verifyUpgrade := func(t *testing.T, dialector gorm.Dialector) {
		t.Helper()
		var alterCount atomic.Int32
		countingLogger := &alterCountingLogger{alters: &alterCount}
		db, err := gorm.Open(dialector, &gorm.Config{Logger: countingLogger})
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { _ = sqlDB.Close() })

		require.NoError(t, db.Table("agents").AutoMigrate(&legacyAgent{}))
		assert.False(t, db.Migrator().HasColumn(&Agent{}, "portal_config"))
		require.NoError(t, db.Table("agents").Create(&legacyAgent{
			UserID:                101,
			Code:                  "AG-10001",
			Name:                  "Legacy Agent",
			Status:                AgentStatusActive,
			SubdomainPrefix:       "legacy",
			BrandName:             "Legacy Brand",
			DefaultWholesaleRatio: "1.000000",
			DefaultSubUserGroup:   "default",
			AllowSelfRegister:     1,
			MaxSubUsers:           500,
			CreatedAt:             1700000000,
			UpdatedAt:             1700000000,
		}).Error)

		// Pass 1: upgrades legacy table by adding portal_config.
		require.NoError(t, db.AutoMigrate(&Agent{}))
		assert.True(t, db.Migrator().HasColumn(&Agent{}, "portal_config"))

		// Pass 2: must be completely idempotent (0 ALTER TABLE statements).
		alterCount.Store(0)
		require.NoError(t, db.AutoMigrate(&Agent{}))
		assert.Equal(t, int32(0), alterCount.Load(), "second AutoMigrate pass must issue 0 ALTER TABLE statements")

		// Legacy row with NULL portal_config scans cleanly to defaults.
		var loaded Agent
		require.NoError(t, db.Where("subdomain_prefix = ?", "legacy").First(&loaded).Error)
		cfg := AgentPortalConfig(loaded.PortalConfig).WithDefaults()
		assert.Equal(t, "default", cfg.Theme.Preset)
		assert.Equal(t, "default_branded", cfg.Content.HomeMode)
		assert.True(t, cfg.Navigation.EffectiveShowHome())
		assert.False(t, cfg.Navigation.EffectiveShowRankings())

		// Round-trip write and read back non-default portal_config.
		updated := DefaultAgentPortalConfig()
		updated.Theme.Preset = "rose-garden"
		updated.Theme.PrimaryColor = "#e11d48"
		updated.Content.HomeMode = "structured"
		require.NoError(t, db.Model(&Agent{}).Where("id = ?", loaded.ID).Update("portal_config", PortalConfigJSON(updated)).Error)

		var reloaded Agent
		require.NoError(t, db.Where("id = ?", loaded.ID).First(&reloaded).Error)
		assert.Equal(t, "rose-garden", AgentPortalConfig(reloaded.PortalConfig).Theme.Preset)
		assert.Equal(t, "#e11d48", AgentPortalConfig(reloaded.PortalConfig).Theme.PrimaryColor)
		assert.Equal(t, "structured", AgentPortalConfig(reloaded.PortalConfig).Content.HomeMode)
	}

	t.Run("sqlite_file_upgrade", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "agents_upgrade.db")
		verifyUpgrade(t, sqlite.Open(dbPath))
	})

	if pgDSN := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN")); pgDSN != "" {
		t.Run("postgres_simple_protocol_upgrade", func(t *testing.T) {
			verifyUpgrade(t, postgres.New(postgres.Config{
				DSN:                  pgDSN,
				PreferSimpleProtocol: true,
			}))
		})
	}
}

type alterCountingLogger struct {
	alters *atomic.Int32
}

func (l *alterCountingLogger) LogMode(logger.LogLevel) logger.Interface { return l }
func (l *alterCountingLogger) Info(context.Context, string, ...any)     {}
func (l *alterCountingLogger) Warn(context.Context, string, ...any)     {}
func (l *alterCountingLogger) Error(context.Context, string, ...any)    {}
func (l *alterCountingLogger) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, _ := fc()
	if strings.Contains(strings.ToUpper(sql), "ALTER TABLE") {
		l.alters.Add(1)
	}
}

func TestAgentDisableSubOnlineTopUpLegacyUpgradeAndIdempotency(t *testing.T) {
	runUpgradeSuite := func(t *testing.T, db *gorm.DB, dbType common.DatabaseType, alterCount *atomic.Int32) {
		t.Helper()
		oldDB := DB
		oldRedis := common.RedisEnabled
		oldMainType := common.MainDatabaseType()
		oldCfg := agent_setting.GetConfig()
		DB = db
		common.RedisEnabled = false
		common.SetMainDatabaseType(dbType)
		initCol()
		agent_setting.SetConfig(agent_setting.Config{Enabled: true, RootDomain: "28.al", PrimaryDomain: "new.28.al"})
		t.Cleanup(func() {
			DB = oldDB
			common.RedisEnabled = oldRedis
			common.SetMainDatabaseType(oldMainType)
			initCol()
			agent_setting.SetConfig(oldCfg)
		})

		require.NoError(t, db.AutoMigrate(&User{}, &UserSession{}, &SystemTask{}))
		// Ensure clean legacy starting state when sharing a test database across subtests.
		_ = db.Migrator().DropTable(
			&AgentAuditLog{},
			&AgentProfitRecord{},
			&AgentLedger{},
			&AgentPriceRule{},
			&AgentPricingTemplate{},
			&AgentSubUser{},
			&Agent{},
		)
		// 1. Simulate legacy agents table WITHOUT disable_sub_online_topup column.
		type LegacyAgent struct {
			ID                      int64          `gorm:"primaryKey"`
			UserID                  int            `gorm:"not null;uniqueIndex:uk_agents_user_id"`
			Code                    string         `gorm:"type:varchar(32);not null;uniqueIndex:uk_agents_code"`
			Name                    string         `gorm:"type:varchar(64);not null"`
			Status                  int            `gorm:"not null;default:1;index:idx_agents_status"`
			SubdomainPrefix         string         `gorm:"type:varchar(32);not null;uniqueIndex:uk_agents_subdomain_prefix"`
			BrandName               string         `gorm:"type:varchar(64);not null;default:''"`
			LogoURL                 string         `gorm:"type:varchar(512);not null;default:''"`
			FooterHTML              string         `gorm:"type:text"`
			ContactInfo             string         `gorm:"type:varchar(255);not null;default:''"`
			DefaultWholesaleRatio   DecimalString  `gorm:"type:decimal(18,6);not null;default:1.000000"`
			AllowedModels           StringListJSON `gorm:"type:text"`
			AllowedGroups           StringListJSON `gorm:"type:text"`
			DefaultSubUserGroup     string         `gorm:"type:varchar(64);not null;default:'default'"`
			DefaultTemplateID       int64          `gorm:"not null;default:0"`
			AllowSelfRegister       int            `gorm:"not null;default:1"`
			EnforceAPIHostIsolation int            `gorm:"not null;default:0"`
			RegisterWelcomeQuota    int64          `gorm:"type:bigint;not null;default:0"`
			MaxSubUsers             int            `gorm:"not null;default:500"`
			InitialWalletQuota      int64          `gorm:"type:bigint;not null;default:0"`
			InitialUsedQuota        int64          `gorm:"type:bigint;not null;default:0"`
			Remark                  string         `gorm:"type:varchar(255);not null;default:''"`
			CreatedAt               int64          `gorm:"type:bigint;not null;index"`
			UpdatedAt               int64          `gorm:"type:bigint;not null"`
		}
		require.NoError(t, db.Table("agents").AutoMigrate(&LegacyAgent{}))
		legacyRow := LegacyAgent{
			UserID: 9001, Code: "AG-LEGACY1", Name: "Legacy Agent", Status: AgentStatusActive,
			SubdomainPrefix: "legacyag", DefaultWholesaleRatio: "1.000000", DefaultSubUserGroup: "default",
			AllowSelfRegister: 1, MaxSubUsers: 500, CreatedAt: 1700000000, UpdatedAt: 1700000000,
		}
		require.NoError(t, db.Table("agents").Create(&legacyRow).Error)
		assert.False(t, db.Migrator().HasColumn("agents", "disable_sub_online_topup"))

		// 2. Pass 1 migration upgrades legacy schema cleanly; existing row defaults to 0 (allow = true).
		require.NoError(t, migrateAgentTables())
		assert.True(t, db.Migrator().HasColumn("agents", "disable_sub_online_topup"))

		upgraded, err := GetAgentByID(legacyRow.ID)
		require.NoError(t, err)
		assert.Equal(t, 0, upgraded.DisableSubOnlineTopUp)
		assert.True(t, upgraded.AllowsSubOnlineTopUp())

		// 3. Create new agent with explicit allow_sub_online_topup=false -> persists 1.
		allowFalse := false
		disabledAgent, _, err := CreateAgentTx(CreateAgentParams{
			Username: "ag_off_user", Password: "StrongPass123!", Name: "Off Agent", SubdomainPrefix: "offagent",
			AllowSubOnlineTopUp: &allowFalse,
		})
		require.NoError(t, err)
		reloadedOff, err := GetAgentByID(disabledAgent.ID)
		require.NoError(t, err)
		assert.Equal(t, 1, reloadedOff.DisableSubOnlineTopUp)
		assert.False(t, reloadedOff.AllowsSubOnlineTopUp())

		// 4. Toggle false -> true -> false via UpdateAgentTx persists cleanly both ways.
		allowTrue := true
		_, _, err = UpdateAgentTx(disabledAgent.ID, UpdateAgentParams{AllowSubOnlineTopUp: &allowTrue})
		require.NoError(t, err)
		reloadedOn, err := GetAgentByID(disabledAgent.ID)
		require.NoError(t, err)
		assert.Equal(t, 0, reloadedOn.DisableSubOnlineTopUp)
		assert.True(t, reloadedOn.AllowsSubOnlineTopUp())

		_, _, err = UpdateAgentTx(disabledAgent.ID, UpdateAgentParams{AllowSubOnlineTopUp: &allowFalse})
		require.NoError(t, err)
		reloadedOff2, err := GetAgentByID(disabledAgent.ID)
		require.NoError(t, err)
		assert.Equal(t, 1, reloadedOff2.DisableSubOnlineTopUp)

		// 5. Verify non-zero SUM(CASE WHEN ...) scanning in ListAgentSubUsers AND
		// TransferAgentSubUserQuotaTx("recall") on this dialect (including PG PreferSimpleProtocol).
		require.NoError(t, db.AutoMigrate(&TopUp{}))
		_, _, err = PlatformFundAgentTx(disabledAgent.ID, "fund", 10_000_000, "db-compat-fund-0001", 1, "root", "seed")
		require.NoError(t, err)
		subUser, _, _, err := CreateAgentSubUserTx(CreateAgentSubUserParams{
			AgentID:              disabledAgent.ID,
			Username:             "pg_compat_sub",
			Password:             "StrongPass123!",
			InitialTransferQuota: 1_000_000,
			TransferLedgerType:   AgentLedgerTypeRegisterBonus,
			IdempotencyKey:       "db-compat-bonus-0001",
			OperatorUserID:       disabledAgent.UserID,
			OperatorRole:         "agent",
		})
		require.NoError(t, err)
		_, _, err = TransferAgentSubUserQuotaTx(disabledAgent.ID, subUser.Id, "transfer", 3_000_000, "db-compat-xfer-0001", disabledAgent.UserID, "xfer")
		require.NoError(t, err)
		_, _, err = TransferAgentSubUserQuotaTx(disabledAgent.ID, subUser.Id, "recall", 500_000, "db-compat-rc1-0001", disabledAgent.UserID, "rc1")
		require.NoError(t, err)
		// Net transferred = 1M bonus + 3M transfer - 0.5M recall = 3.5M.
		// Add 2M sub-user online top-up -> balance 5.5M, max_recallable_quota stays 3.5M.
		require.NoError(t, db.Create(&TopUp{
			UserId:          subUser.Id,
			Amount:          4,
			Money:           4,
			TradeNo:         "DB-COMPAT-ONLINE-1",
			PaymentMethod:   "alipay",
			PaymentProvider: PaymentProviderEpay,
			Status:          common.TopUpStatusPending,
		}).Error)
		_, err = RechargeEpay("DB-COMPAT-ONLINE-1", "alipay", "127.0.0.1")
		require.NoError(t, err)

		rows, total, err := ListAgentSubUsers(disabledAgent.ID, AgentSubUserListFilter{}, 0, 10)
		require.NoError(t, err)
		assert.Equal(t, int64(1), total)
		require.Len(t, rows, 1)
		assert.Equal(t, subUser.Id, rows[0].UserID)
		assert.Equal(t, int64(5_500_000), rows[0].Quota)
		assert.Equal(t, int64(3_500_000), rows[0].MaxRecallableQuota)

		// Recall exceeding net transferred (3.5M) must fail with ErrAgentRecallExceedsTransferred.
		_, _, err = TransferAgentSubUserQuotaTx(disabledAgent.ID, subUser.Id, "recall", 3_500_001, "db-compat-over-0001", disabledAgent.UserID, "over")
		assert.ErrorIs(t, err, ErrAgentRecallExceedsTransferred)

		// Recall within net transferred succeeds and reduces max_recallable_quota accordingly.
		_, _, err = TransferAgentSubUserQuotaTx(disabledAgent.ID, subUser.Id, "recall", 1_000_000, "db-compat-rc2-0001", disabledAgent.UserID, "rc2")
		require.NoError(t, err)
		rows, _, err = ListAgentSubUsers(disabledAgent.ID, AgentSubUserListFilter{}, 0, 10)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, int64(4_500_000), rows[0].Quota)
		assert.Equal(t, int64(2_500_000), rows[0].MaxRecallableQuota)

		// 6. Pass 2 AutoMigrate MUST be 100% idempotent (0 ALTER TABLE statements).
		alterCount.Store(0)
		require.NoError(t, migrateAgentTables())
		assert.Equal(t, int32(0), alterCount.Load(), "Pass 2 AutoMigrate must issue 0 ALTER TABLE statements")
	}

	t.Run("sqlite", func(t *testing.T) {
		var alters atomic.Int32
		dsn := fmt.Sprintf("file:%s_sqlite?mode=memory&cache=shared", t.Name())
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: &alterCountingLogger{alters: &alters}})
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
		runUpgradeSuite(t, db, common.DatabaseTypeSQLite, &alters)
	})

	if pgDSN := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN")); pgDSN != "" {
		t.Run("postgres_simple_protocol", func(t *testing.T) {
			var alters atomic.Int32
			db, err := gorm.Open(postgres.New(postgres.Config{
				DSN:                  pgDSN,
				PreferSimpleProtocol: true,
			}), &gorm.Config{Logger: &alterCountingLogger{alters: &alters}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			runUpgradeSuite(t, db, common.DatabaseTypePostgreSQL, &alters)
		})
	}

	if mysqlDSN := strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN")); mysqlDSN != "" {
		t.Run("mysql", func(t *testing.T) {
			var alters atomic.Int32
			db, err := gorm.Open(mysql.Open(mysqlDSN), &gorm.Config{Logger: &alterCountingLogger{alters: &alters}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			runUpgradeSuite(t, db, common.DatabaseTypeMySQL, &alters)
		})
	}
}

type ddlAndUpdateCountingLogger struct {
	alters  *atomic.Int32
	updates *atomic.Int32
}

func (l *ddlAndUpdateCountingLogger) LogMode(logger.LogLevel) logger.Interface { return l }
func (l *ddlAndUpdateCountingLogger) Info(context.Context, string, ...any)     {}
func (l *ddlAndUpdateCountingLogger) Warn(context.Context, string, ...any)     {}
func (l *ddlAndUpdateCountingLogger) Error(context.Context, string, ...any)    {}
func (l *ddlAndUpdateCountingLogger) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, _ := fc()
	upper := strings.ToUpper(strings.TrimSpace(sql))
	if strings.Contains(upper, "ALTER TABLE") {
		l.alters.Add(1)
	}
	if strings.HasPrefix(upper, "UPDATE ") {
		l.updates.Add(1)
	}
}

func TestAgent3LevelLegacyUpgradeAndIdempotency(t *testing.T) {
	run3LevelUpgrade := func(t *testing.T, db *gorm.DB, dbType common.DatabaseType, alterCount, updateCount *atomic.Int32) {
		t.Helper()
		oldDB := DB
		oldRedis := common.RedisEnabled
		oldMainType := common.MainDatabaseType()
		oldCfg := agent_setting.GetConfig()
		DB = db
		common.RedisEnabled = false
		common.SetMainDatabaseType(dbType)
		initCol()
		agent_setting.SetConfig(agent_setting.Config{Enabled: true, RootDomain: "28.al", PrimaryDomain: "new.28.al"})
		t.Cleanup(func() {
			DB = oldDB
			common.RedisEnabled = oldRedis
			common.SetMainDatabaseType(oldMainType)
			initCol()
			agent_setting.SetConfig(oldCfg)
		})

		require.NoError(t, db.AutoMigrate(&User{}, &UserSession{}, &SystemTask{}))
		_ = db.Migrator().DropTable(
			&AgentApplication{},
			&AgentAuditLog{},
			&AgentProfitRecord{},
			&AgentLedger{},
			&AgentPriceRule{},
			&AgentPricingTemplate{},
			&AgentSubUser{},
			&Agent{},
		)

		// 1. Seed legacy single-level origin/main schema (agents without 3-level cols,
		// agent_profit_records with legacy single-column uniqueIndex uk_apr_source_event_key,
		// agent_ledger without related_agent_id).
		type LegacyAgentV1 struct {
			ID                      int64            `gorm:"primaryKey"`
			UserID                  int              `gorm:"not null;uniqueIndex:uk_agents_user_id"`
			Code                    string           `gorm:"type:varchar(32);not null;uniqueIndex:uk_agents_code"`
			Name                    string           `gorm:"type:varchar(64);not null"`
			Status                  int              `gorm:"not null;default:1;index:idx_agents_status"`
			SubdomainPrefix         string           `gorm:"type:varchar(32);not null;uniqueIndex:uk_agents_subdomain_prefix"`
			BrandName               string           `gorm:"type:varchar(64);not null;default:''"`
			LogoURL                 string           `gorm:"type:varchar(512);not null;default:''"`
			FooterHTML              string           `gorm:"type:text"`
			ContactInfo             string           `gorm:"type:varchar(255);not null;default:''"`
			PortalConfig            PortalConfigJSON `gorm:"type:text"`
			DefaultWholesaleRatio   DecimalString    `gorm:"type:decimal(18,6);not null;default:1.000000"`
			AllowedModels           StringListJSON   `gorm:"type:text"`
			AllowedGroups           StringListJSON   `gorm:"type:text"`
			DefaultSubUserGroup     string           `gorm:"type:varchar(64);not null;default:'default'"`
			DefaultTemplateID       int64            `gorm:"not null;default:0"`
			AllowSelfRegister       int              `gorm:"not null;default:1"`
			DisableSubOnlineTopUp   int              `gorm:"column:disable_sub_online_topup;type:int;not null;default:0"`
			EnforceAPIHostIsolation int              `gorm:"not null;default:0"`
			RegisterWelcomeQuota    int64            `gorm:"type:bigint;not null;default:0"`
			MaxSubUsers             int              `gorm:"not null;default:500"`
			InitialWalletQuota      int64            `gorm:"type:bigint;not null;default:0"`
			InitialUsedQuota        int64            `gorm:"type:bigint;not null;default:0"`
			Remark                  string           `gorm:"type:varchar(255);not null;default:''"`
			CreatedAt               int64            `gorm:"type:bigint;not null;index"`
			UpdatedAt               int64            `gorm:"type:bigint;not null"`
		}
		type LegacyProfitV1 struct {
			ID                 int64         `gorm:"primaryKey"`
			SourceEventKey     string        `gorm:"type:varchar(128);not null;uniqueIndex:uk_apr_source_event_key"`
			SourceLogID        int64         `gorm:"type:bigint;not null;default:0;index:idx_apr_source_log_id"`
			SourceRequestID    string        `gorm:"type:varchar(64);not null;default:'';index:idx_apr_request_id"`
			SourceTaskID       string        `gorm:"type:varchar(191);not null;default:'';index:idx_apr_task_id"`
			AgentID            int64         `gorm:"not null;index:idx_apr_agent_status_settle,priority:1"`
			SubUserID          int           `gorm:"not null;index:idx_apr_sub_created,priority:1"`
			ModelName          string        `gorm:"type:varchar(128);not null;index"`
			IsAsyncTask        int           `gorm:"not null;default:0"`
			UpstreamGroupRatio DecimalString `gorm:"type:decimal(18,6);not null;default:1.000000"`
			WholesaleRatio     DecimalString `gorm:"type:decimal(18,6);not null"`
			RetailRatio        DecimalString `gorm:"type:decimal(18,6);not null"`
			PricingSnapshot    JSONText      `gorm:"type:text"`
			RetailQuota        int64         `gorm:"type:bigint;not null;default:0"`
			WholesaleQuota     int64         `gorm:"type:bigint;not null;default:0"`
			ProfitQuota        int64         `gorm:"type:bigint;not null;default:0"`
			Status             string        `gorm:"type:varchar(16);not null;index:idx_apr_agent_status_settle,priority:2"`
			SettleEligible     int           `gorm:"not null;default:0;index:idx_apr_agent_status_settle,priority:3"`
			SettleAfter        int64         `gorm:"type:bigint;not null;default:0;index:idx_apr_agent_status_settle,priority:4"`
			SettledAt          int64         `gorm:"type:bigint;not null;default:0"`
			SettlementBatchID  string        `gorm:"type:varchar(64);not null;default:'';index"`
			LedgerID           int64         `gorm:"type:bigint;not null;default:0"`
			ReversedAt         int64         `gorm:"type:bigint;not null;default:0"`
			ReverseReason      string        `gorm:"type:varchar(255);not null;default:''"`
			ReverseLedgerID    int64         `gorm:"type:bigint;not null;default:0"`
			CreatedAt          int64         `gorm:"type:bigint;not null;index:idx_apr_sub_created,priority:2"`
			UpdatedAt          int64         `gorm:"type:bigint;not null"`
		}
		type LegacyLedgerV1 struct {
			ID               int64  `gorm:"primaryKey"`
			IdempotencyKey   string `gorm:"type:varchar(128);not null;uniqueIndex:uk_al_idempotency_key"`
			AgentID          int64  `gorm:"not null;index:idx_al_agent_created,priority:1;index:idx_al_agent_type,priority:1"`
			SubUserID        int    `gorm:"not null;default:0;index:idx_al_sub_user"`
			Type             string `gorm:"type:varchar(32);not null;index:idx_al_agent_type,priority:2"`
			Amount           int64  `gorm:"type:bigint;not null"`
			AgentQuotaBefore int64  `gorm:"type:bigint;not null"`
			AgentQuotaAfter  int64  `gorm:"type:bigint;not null"`
			SubQuotaBefore   int64  `gorm:"type:bigint;not null;default:0"`
			SubQuotaAfter    int64  `gorm:"type:bigint;not null;default:0"`
			OperatorUserID   int    `gorm:"not null;default:0"`
			OperatorRole     string `gorm:"type:varchar(16);not null;default:'system'"`
			RefID            string `gorm:"type:varchar(128);not null;default:'';index"`
			Remark           string `gorm:"type:varchar(255);not null;default:''"`
			CreatedAt        int64  `gorm:"type:bigint;not null;index:idx_al_agent_created,priority:2"`
		}

		require.NoError(t, db.Table("agents").AutoMigrate(&LegacyAgentV1{}))
		require.NoError(t, db.Table("agent_profit_records").AutoMigrate(&LegacyProfitV1{}))
		require.NoError(t, db.Table("agent_ledger").AutoMigrate(&LegacyLedgerV1{}))
		assert.True(t, db.Migrator().HasIndex(&AgentProfitRecord{}, "uk_apr_source_event_key"))

		legA := LegacyAgentV1{
			UserID: 7101, Code: "AG-10001", Name: "Legacy L1 A", Status: AgentStatusActive,
			SubdomainPrefix: "legl1a", DefaultWholesaleRatio: "0.800000", DefaultSubUserGroup: "default",
			AllowSelfRegister: 1, MaxSubUsers: 500, CreatedAt: 1700000000, UpdatedAt: 1700000000,
		}
		legB := LegacyAgentV1{
			UserID: 7102, Code: "AG-10002", Name: "Legacy L1 B", Status: AgentStatusActive,
			SubdomainPrefix: "legl1b", DefaultWholesaleRatio: "0.900000", DefaultSubUserGroup: "default",
			AllowSelfRegister: 1, MaxSubUsers: 500, CreatedAt: 1700000001, UpdatedAt: 1700000001,
		}
		require.NoError(t, db.Table("agents").Create(&legA).Error)
		require.NoError(t, db.Table("agents").Create(&legB).Error)

		legProfit := LegacyProfitV1{
			SourceEventKey: "consume:legacy-req-1", AgentID: legA.ID, SubUserID: 8101,
			ModelName: "gpt-4o", UpstreamGroupRatio: "1.000000", WholesaleRatio: "0.800000", RetailRatio: "1.200000",
			RetailQuota: 12000, WholesaleQuota: 8000, ProfitQuota: 4000,
			Status: AgentProfitStatusSettled, CreatedAt: 1700000010, UpdatedAt: 1700000010,
		}
		require.NoError(t, db.Table("agent_profit_records").Create(&legProfit).Error)

		legLedger := LegacyLedgerV1{
			IdempotencyKey: "legacy-fund-0001", AgentID: legA.ID, Type: AgentLedgerTypePlatformFund,
			Amount: 500000, AgentQuotaBefore: 0, AgentQuotaAfter: 500000, CreatedAt: 1700000005,
		}
		require.NoError(t, db.Table("agent_ledger").Create(&legLedger).Error)

		// 2. Pass 1 migration upgrades schema, drops uk_apr_source_event_key, creates uk_apr_event_agent,
		// and backfills legacy L1 agents & profit rows.
		require.NoError(t, migrateAgentTables())

		assert.False(t, db.Migrator().HasIndex(&AgentProfitRecord{}, "uk_apr_source_event_key"), "legacy single-column unique index must be dropped")
		assert.False(t, db.Migrator().HasConstraint(&AgentProfitRecord{}, "uk_apr_source_event_key"), "legacy single-column unique constraint must be dropped")
		assert.True(t, db.Migrator().HasIndex(&AgentProfitRecord{}, "uk_apr_event_agent"), "composite unique index uk_apr_event_agent must exist")

		upgradedA, err := GetAgentByID(legA.ID)
		require.NoError(t, err)
		assert.Equal(t, 1, upgradedA.Level)
		assert.Equal(t, int64(0), upgradedA.ParentAgentID)
		assert.Equal(t, legA.ID, upgradedA.RootAgentID)
		assert.Equal(t, fmt.Sprintf("/%d/", legA.ID), upgradedA.AncestorPath)
		assert.Equal(t, 0, upgradedA.AllowCreateSubAgent)
		assert.Equal(t, 0, upgradedA.MaxSubAgents)
		assert.Equal(t, 0, upgradedA.DisableSelfOnlineTopUp)
		assert.True(t, upgradedA.AllowsSelfOnlineTopUp())

		upgradedB, err := GetAgentByID(legB.ID)
		require.NoError(t, err)
		assert.Equal(t, fmt.Sprintf("/%d/", legB.ID), upgradedB.AncestorPath)
		assert.Equal(t, legB.ID, upgradedB.RootAgentID)

		var upgradedProfit AgentProfitRecord
		require.NoError(t, db.Where("id = ?", legProfit.ID).First(&upgradedProfit).Error)
		assert.Equal(t, legA.ID, upgradedProfit.SourceAgentID)
		assert.Equal(t, int64(0), upgradedProfit.ChildAgentID)
		assert.Equal(t, 1, upgradedProfit.BeneficiaryLevel)
		assert.Equal(t, AgentConsumeSourceSubUser, upgradedProfit.ConsumeSource)
		assert.Equal(t, 1, upgradedProfit.IsLeafHop)

		// Verify composite uniqueness: 3 hops with SAME source_event_key and DISTINCT agent_ids succeed,
		// while duplicating (source_event_key, agent_id) fails.
		for idx, aid := range []int64{legA.ID, legB.ID, 9999} {
			rec := AgentProfitRecord{
				SourceEventKey: "consume:multi-hop-event-1", AgentID: aid, SourceAgentID: 9999,
				BeneficiaryLevel: idx + 1, ConsumeSource: AgentConsumeSourceSubUser,
				IsLeafHop: boolInt(idx == 2), SubUserID: 8888, ModelName: "gpt-4o",
				UpstreamGroupRatio: "1.000000", WholesaleRatio: "1.000000", RetailRatio: "1.200000",
				Status: AgentProfitStatusPending, CreatedAt: 1700000020, UpdatedAt: 1700000020,
			}
			affected, insertErr := InsertAgentProfitRecordIdempotent(db, &rec)
			require.NoError(t, insertErr)
			assert.Equal(t, int64(1), affected)
		}
		// Verify explicit IsLeafHop=0 persisted faithfully (not silently turned into 1 by default:1).
		var overrideRow AgentProfitRecord
		require.NoError(t, db.Where("source_event_key = ? AND agent_id = ?", "consume:multi-hop-event-1", legA.ID).First(&overrideRow).Error)
		assert.Equal(t, 0, overrideRow.IsLeafHop)

		// Idempotent conflict check: duplicate (source_event_key, agent_id) inserts 0 rows (DoNothing)
		// and raw Create rejects with unique constraint error.
		dupRec := AgentProfitRecord{
			SourceEventKey: "consume:multi-hop-event-1", AgentID: legA.ID, SourceAgentID: 9999,
			BeneficiaryLevel: 1, ConsumeSource: AgentConsumeSourceSubUser, IsLeafHop: 0,
			SubUserID: 8888, ModelName: "gpt-4o", UpstreamGroupRatio: "1.000000", WholesaleRatio: "1.000000",
			RetailRatio: "1.200000", Status: AgentProfitStatusPending, CreatedAt: 1700000021, UpdatedAt: 1700000021,
		}
		dupAffected, dupIdemErr := InsertAgentProfitRecordIdempotent(db, &dupRec)
		require.NoError(t, dupIdemErr)
		assert.Equal(t, int64(0), dupAffected)
		assert.Error(t, db.Create(&dupRec).Error, "duplicate (source_event_key, agent_id) must be rejected by uk_apr_event_agent")

		// 3. Pass 2 MUST issue strictly 0 ALTER TABLE and 0 UPDATE statements!
		alterCount.Store(0)
		updateCount.Store(0)
		require.NoError(t, migrateAgentTables())
		assert.Equal(t, int32(0), alterCount.Load(), "Pass 2 migrateAgentTables must issue 0 ALTER TABLE statements")
		assert.Equal(t, int32(0), updateCount.Load(), "Pass 2 migrateAgentTables must issue 0 UPDATE statements")
	}

	t.Run("sqlite", func(t *testing.T) {
		var alters, updates atomic.Int32
		dsn := fmt.Sprintf("file:%s_sqlite?mode=memory&cache=shared", t.Name())
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: &ddlAndUpdateCountingLogger{alters: &alters, updates: &updates}})
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
		run3LevelUpgrade(t, db, common.DatabaseTypeSQLite, &alters, &updates)
	})

	if pgDSN := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN")); pgDSN != "" {
		t.Run("postgres_simple_protocol", func(t *testing.T) {
			var alters, updates atomic.Int32
			db, err := gorm.Open(postgres.New(postgres.Config{
				DSN:                  pgDSN,
				PreferSimpleProtocol: true,
			}), &gorm.Config{Logger: &ddlAndUpdateCountingLogger{alters: &alters, updates: &updates}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			run3LevelUpgrade(t, db, common.DatabaseTypePostgreSQL, &alters, &updates)
		})
	}

	if mysqlDSN := strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN")); mysqlDSN != "" {
		t.Run("mysql", func(t *testing.T) {
			var alters, updates atomic.Int32
			db, err := gorm.Open(mysql.Open(mysqlDSN), &gorm.Config{Logger: &ddlAndUpdateCountingLogger{alters: &alters, updates: &updates}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			run3LevelUpgrade(t, db, common.DatabaseTypeMySQL, &alters, &updates)
		})
	}
}

func TestAgent3LevelHierarchyCreateTransferAndCascade(t *testing.T) {
	db := setupAgentTestDB(t)
	prev := agent_setting.GetConfig()
	t.Cleanup(func() { agent_setting.SetConfig(prev) })
	agent_setting.SetConfig(agent_setting.Config{Enabled: true, RootDomain: "28.al", PrimaryDomain: "new.28.al"})

	// 1. Create L1 with allow_create_sub_agent disabled by default.
	l1, l1User, err := CreateAgentTx(CreateAgentParams{
		Username: "l1_owner", Password: "StrongPass123!", Name: "Alice L1",
		SubdomainPrefix: "alice", DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
		AllowedModels: []string{"gpt-4o", "claude-3-5-sonnet", "o3"},
		AllowedGroups: []string{"default", "vip"},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, l1.Level)
	assert.Equal(t, int64(0), l1.ParentAgentID)
	assert.Equal(t, l1.ID, l1.RootAgentID)
	assert.Equal(t, fmt.Sprintf("/%d/", l1.ID), l1.AncestorPath)
	assert.Equal(t, 0, l1.AllowCreateSubAgent)
	assert.Equal(t, 0, l1.MaxSubAgents)
	assert.True(t, l1.AllowsSelfOnlineTopUp())

	_, _, err = PlatformFundAgentTx(l1.ID, "fund", 10_000_000, "l1-fund-init-0001", 1, "root", "fund L1")
	require.NoError(t, err)

	// Disabled L1 cannot create L2.
	_, _, _, err = CreateChildAgentTx(CreateChildAgentParams{
		ParentAgentID: l1.ID, Username: "l2_blocked", Password: "StrongPass123!",
		Name: "Blocked L2", SubdomainPrefix: "blocked2",
		DefaultWholesaleRatio: decimal.RequireFromString("1.0"),
	})
	assert.ErrorIs(t, err, ErrAgentSubAgentCreationDisabled)

	// Enable allow_create_sub_agent on L1 -> defaults max_sub_agents = 10, then narrow to 1 to test cap.
	one := 1
	_, l1Enabled, err := UpdateAgentTx(l1.ID, UpdateAgentParams{AllowCreateSubAgent: &one})
	require.NoError(t, err)
	assert.Equal(t, 1, l1Enabled.AllowCreateSubAgent)
	assert.Equal(t, DefaultMaxSubAgents, l1Enabled.MaxSubAgents)

	capOne := 1
	_, _, err = UpdateAgentTx(l1.ID, UpdateAgentParams{MaxSubAgents: &capOne})
	require.NoError(t, err)

	// Reject child wholesale below parent floor (0.7 < 0.8).
	_, _, _, err = CreateChildAgentTx(CreateChildAgentParams{
		ParentAgentID: l1.ID, Username: "l2_loww", Password: "StrongPass123!",
		Name: "Low W L2", SubdomainPrefix: "lowwl2",
		DefaultWholesaleRatio: decimal.RequireFromString("0.7"),
	})
	assert.ErrorIs(t, err, ErrAgentWholesaleBelowParent)

	// Reject child whitelist exceeding parent whitelist.
	_, _, _, err = CreateChildAgentTx(CreateChildAgentParams{
		ParentAgentID: l1.ID, Username: "l2_badm", Password: "StrongPass123!",
		Name: "Bad Models L2", SubdomainPrefix: "badml2",
		DefaultWholesaleRatio: decimal.RequireFromString("1.0"),
		AllowedModels:         []string{"gpt-4o", "gemini-2.5-pro"},
	})
	assert.ErrorIs(t, err, ErrAgentWhitelistExceedsParent)

	// Create L2 with atomic initial transfer 3,000,000 and allow_create_sub_agent=1.
	l2, l2User, initLedger, err := CreateChildAgentTx(CreateChildAgentParams{
		ParentAgentID:         l1.ID,
		Username:              "l2_owner",
		Password:              "StrongPass123!",
		Name:                  "Bob L2",
		SubdomainPrefix:       "bob",
		DefaultWholesaleRatio: decimal.RequireFromString("1.1"),
		AllowedModels:         []string{"gpt-4o", "claude-3-5-sonnet"},
		AllowedGroups:         []string{"default"},
		AllowCreateSubAgent:   &one,
		InitialTransferQuota:  3_000_000,
		IdempotencyKey:        "create-l2-init-0001",
		OperatorUserID:        l1User.Id,
		OperatorRole:          "agent",
	})
	require.NoError(t, err)
	require.NotNil(t, initLedger)
	assert.Equal(t, 2, l2.Level)
	assert.Equal(t, l1.ID, l2.ParentAgentID)
	assert.Equal(t, l1.ID, l2.RootAgentID)
	assert.Equal(t, fmt.Sprintf("/%d/%d/", l1.ID, l2.ID), l2.AncestorPath)
	assert.Equal(t, 1, l2.AllowCreateSubAgent)
	assert.Equal(t, capOne, l2.MaxSubAgents, "child max_sub_agents must be bounded by parent.MaxSubAgents")
	assert.Equal(t, int64(0), l2.InitialWalletQuota, "child initial funding uses dual-row ledger, not agent_init_balance")
	assert.Equal(t, 3_000_000, l2User.Quota)

	// Verify child's parent_fund ledger row NEVER leaks parent's wallet balance.
	var l2InitPeer AgentLedger
	require.NoError(t, db.Where("idempotency_key = ?", BuildPeerIdemKey("create-l2-init-0001")).First(&l2InitPeer).Error)
	assert.Equal(t, AgentLedgerTypeParentFund, l2InitPeer.Type)
	assert.Equal(t, l2.ID, l2InitPeer.AgentID)
	assert.Equal(t, l1.ID, l2InitPeer.RelatedAgentID)
	assert.Equal(t, int64(0), l2InitPeer.SubQuotaBefore, "must NOT leak parent wallet balance")
	assert.Equal(t, int64(0), l2InitPeer.SubQuotaAfter, "must NOT leak parent wallet balance")
	assert.Equal(t, 37, len(BuildPeerIdemKey(strings.Repeat("x", 128))))

	// L1 max_sub_agents=1 cap rejects second L2.
	_, _, _, err = CreateChildAgentTx(CreateChildAgentParams{
		ParentAgentID: l1.ID, Username: "l2_second", Password: "StrongPass123!",
		Name: "Second L2", SubdomainPrefix: "second2",
		DefaultWholesaleRatio: decimal.RequireFromString("1.1"),
	})
	assert.ErrorIs(t, err, ErrAgentSubAgentLimitExceeded)

	// Create L3 under L2 — even if caller passes AllowCreateSubAgent=1, L3 MUST hard-enforce 0!
	l3, l3User, _, err := CreateChildAgentTx(CreateChildAgentParams{
		ParentAgentID:         l2.ID,
		Username:              "l3_owner",
		Password:              "StrongPass123!",
		Name:                  "Carol L3",
		SubdomainPrefix:       "carol",
		DefaultWholesaleRatio: decimal.RequireFromString("1.4"),
		AllowedModels:         []string{"gpt-4o"},
		AllowCreateSubAgent:   &one,
		InitialTransferQuota:  1_000_000,
		IdempotencyKey:        "create-l3-init-0001",
		OperatorUserID:        l2User.Id,
		OperatorRole:          "agent",
	})
	require.NoError(t, err)
	assert.Equal(t, 3, l3.Level)
	assert.Equal(t, l2.ID, l3.ParentAgentID)
	assert.Equal(t, l1.ID, l3.RootAgentID)
	assert.Equal(t, fmt.Sprintf("/%d/%d/%d/", l1.ID, l2.ID, l3.ID), l3.AncestorPath)
	assert.Equal(t, 0, l3.AllowCreateSubAgent, "L3 must hard-enforce allow_create_sub_agent=0")
	assert.Equal(t, 0, l3.MaxSubAgents, "L3 must hard-enforce max_sub_agents=0")
	assert.Equal(t, 1_000_000, l3User.Quota)

	// L3 cannot create L4 and cannot enable allow_create_sub_agent.
	_, _, _, err = CreateChildAgentTx(CreateChildAgentParams{
		ParentAgentID: l3.ID, Username: "l4_owner", Password: "StrongPass123!",
		Name: "Forbidden L4", SubdomainPrefix: "forbid4",
		DefaultWholesaleRatio: decimal.RequireFromString("1.5"),
	})
	assert.ErrorIs(t, err, ErrAgentMaxLevelExceeded)
	_, _, err = UpdateAgentTx(l3.ID, UpdateAgentParams{AllowCreateSubAgent: &one})
	assert.ErrorIs(t, err, ErrAgentMaxLevelExceeded)

	// Ancestor chain & descendant queries (zero recursive CTEs).
	chainL3, err := GetAgentAncestorChain(db, l3.ID)
	require.NoError(t, err)
	require.Len(t, chainL3, 3)
	assert.Equal(t, []int64{l1.ID, l2.ID, l3.ID}, []int64{chainL3[0].ID, chainL3[1].ID, chainL3[2].ID})

	descL1, err := ListDescendantAgents(db, l1)
	require.NoError(t, err)
	require.Len(t, descL1, 2)
	assert.Equal(t, []int64{l2.ID, l3.ID}, []int64{descL1[0].ID, descL1[1].ID})

	descL2, err := ListDescendantAgents(db, l2)
	require.NoError(t, err)
	require.Len(t, descL2, 1)
	assert.Equal(t, l3.ID, descL2[0].ID)

	descL3, err := ListDescendantAgents(db, l3)
	require.NoError(t, err)
	assert.Empty(t, descL3)

	// Direct-parent boundary: L1 cannot directly transfer to L3.
	_, _, err = TransferParentChildAgentQuotaTx(l1.ID, l3.ID, "transfer", 100_000, "l1-to-l3-forbid", l1User.Id, "")
	assert.ErrorIs(t, err, ErrAgentNotDirectParent)

	// Parent<->Child transfer + idempotency replay + conflict + anti-cashout recall.
	xfer1, replayed, err := TransferParentChildAgentQuotaTx(l1.ID, l2.ID, "transfer", 500_000, "l1-l2-xfer-0001", l1User.Id, "topup L2")
	require.NoError(t, err)
	assert.False(t, replayed)
	xfer1Replay, replayed, err := TransferParentChildAgentQuotaTx(l1.ID, l2.ID, "transfer", 500_000, "l1-l2-xfer-0001", l1User.Id, "topup L2")
	require.NoError(t, err)
	assert.True(t, replayed)
	assert.Equal(t, xfer1.ID, xfer1Replay.ID)
	_, _, err = TransferParentChildAgentQuotaTx(l1.ID, l2.ID, "transfer", 600_000, "l1-l2-xfer-0001", l1User.Id, "tampered")
	assert.ErrorIs(t, err, ErrAgentIdempotencyConflict)

	// L2 receives 2,000,000 online self top-up (balance = 2,500,000 + 2,000,000 = 4,500,000; net transferred from L1 = 3,500,000).
	require.NoError(t, db.AutoMigrate(&TopUp{}))
	require.NoError(t, db.Create(&TopUp{
		UserId: l2User.Id, Amount: 4, Money: 4, TradeNo: "L2-SELF-TOPUP-1",
		PaymentMethod: "alipay", PaymentProvider: PaymentProviderEpay, Status: common.TopUpStatusPending,
	}).Error)
	_, err = RechargeEpay("L2-SELF-TOPUP-1", "alipay", "127.0.0.1")
	require.NoError(t, err)

	// L1 tries to recall 3,500,001 (> netTransferred 3,500,000 even though L2 wallet is 4,500,000) -> blocked!
	_, _, err = TransferParentChildAgentQuotaTx(l1.ID, l2.ID, "recall", 3_500_001, "l1-l2-rc-over-1", l1User.Id, "cashout attempt")
	assert.ErrorIs(t, err, ErrAgentRecallExceedsTransferred)

	// L1 recalls 1,000,000 within netTransferred -> succeeds and writes zero-leak peer parent_recall row.
	_, replayed, err = TransferParentChildAgentQuotaTx(l1.ID, l2.ID, "recall", 1_000_000, "l1-l2-rc-ok-001", l1User.Id, "valid recall")
	require.NoError(t, err)
	assert.False(t, replayed)
	var peerRecall AgentLedger
	require.NoError(t, db.Where("idempotency_key = ?", BuildPeerIdemKey("l1-l2-rc-ok-001")).First(&peerRecall).Error)
	assert.Equal(t, AgentLedgerTypeParentRecall, peerRecall.Type)
	assert.Equal(t, int64(0), peerRecall.SubQuotaBefore)
	assert.Equal(t, int64(0), peerRecall.SubQuotaAfter)

	// Create sub-users under L2 & L3, seed active sessions across L1/L2/L3/sub-users, then disable L1 -> cascade revoke ALL!
	sub2, _, _, err := CreateAgentSubUserTx(CreateAgentSubUserParams{
		AgentID: l2.ID, Username: "sub_under_l2", Password: "StrongPass123!",
	})
	require.NoError(t, err)
	sub3, _, _, err := CreateAgentSubUserTx(CreateAgentSubUserParams{
		AgentID: l3.ID, Username: "sub_under_l3", Password: "StrongPass123!",
	})
	require.NoError(t, err)

	allTreeUIDs := []int{l1User.Id, l2User.Id, l3User.Id, sub2.Id, sub3.Id}
	now := common.GetTimestamp()
	for idx, uid := range allTreeUIDs {
		require.NoError(t, db.Create(&UserSession{
			SID:             fmt.Sprintf("sess-3level-%d", idx),
			UserID:          uid,
			UserAuthVersion: 1,
			Version:         1,
			RefreshHash:     fmt.Sprintf("hash-3level-%d", idx),
			Status:          UserSessionStatusActive,
			ExpiresAt:       now + 3600,
			CreatedAt:       now,
		}).Error)
	}

	disabled := AgentStatusDisabled
	_, _, affectedUIDs, err := UpdateAgentTxWithAffected(l1.ID, UpdateAgentParams{Status: &disabled})
	require.NoError(t, err)
	assert.ElementsMatch(t, allTreeUIDs, affectedUIDs)

	var remainingActive int64
	require.NoError(t, db.Model(&UserSession{}).Where("user_id IN ? AND status = ?", allTreeUIDs, UserSessionStatusActive).Count(&remainingActive).Error)
	assert.Equal(t, int64(0), remainingActive, "disabling L1 must cascade-revoke sessions for L1, L2, L3, and all their sub-users")
}

func TestAgent3LevelReviewRegressionGuardrails(t *testing.T) {
	db := setupAgentTestDB(t)
	prev := agent_setting.GetConfig()
	t.Cleanup(func() { agent_setting.SetConfig(prev) })
	agent_setting.SetConfig(agent_setting.Config{Enabled: true, RootDomain: "28.al", PrimaryDomain: "new.28.al"})

	// P2-3: negative MaxSubAgents must be rejected even when AllowCreateSubAgent is nil/0.
	negOne := -1
	_, _, err := CreateAgentTx(CreateAgentParams{
		Username: "neg_max_sub", Password: "StrongPass123!", Name: "Neg Max", SubdomainPrefix: "negmax",
		MaxSubAgents: &negOne,
	})
	var valErr *AgentValidationError
	require.ErrorAs(t, err, &valErr, "negative MaxSubAgents must return AgentValidationError even when AllowCreateSubAgent is nil")

	// P1-1: Fail-Close empty group intersection on DefaultSubUserGroup for BOTH CreateChildAgentTx and UpdateAgentTxWithAffected.
	one := 1
	l1, l1User, err := CreateAgentTx(CreateAgentParams{
		Username: "fc_l1", Password: "StrongPass123!", Name: "FC L1", SubdomainPrefix: "fcl1ag",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
		AllowedGroups:         []string{"default", "vip"},
		DefaultSubUserGroup:   "default",
		AllowCreateSubAgent:   &one,
	})
	require.NoError(t, err)
	_, _, err = PlatformFundAgentTx(l1.ID, "fund", 1_000_000, "fc-l1-fund-0001", 1, "root", "seed")
	require.NoError(t, err)

	l2, l2User, _, err := CreateChildAgentTx(CreateChildAgentParams{
		ParentAgentID:         l1.ID,
		Username:              "fc_l2",
		Password:              "StrongPass123!",
		Name:                  "FC L2",
		SubdomainPrefix:       "fcl2ag",
		DefaultWholesaleRatio: decimal.RequireFromString("1.0"),
		AllowedGroups:         []string{"default"},
		DefaultSubUserGroup:   "default",
		AllowCreateSubAgent:   &one,
		OperatorUserID:        l1User.Id,
		OperatorRole:          "agent",
	})
	require.NoError(t, err)

	// Narrow L1 to ["vip"] so L1 ∩ L2 = ∅ (restricted=true, allowed=[]).
	vipOnly := []string{"vip"}
	vipGroup := "vip"
	_, _, err = UpdateAgentTx(l1.ID, UpdateAgentParams{
		AllowedGroups:       &vipOnly,
		DefaultSubUserGroup: &vipGroup,
	})
	require.NoError(t, err)

	// CreateChildAgentTx under L2 with inherited AllowedGroups: nil and DefaultSubUserGroup: "default" MUST fail with AgentValidationError!
	_, _, _, err = CreateChildAgentTx(CreateChildAgentParams{
		ParentAgentID:         l2.ID,
		Username:              "fc_l3_blocked",
		Password:              "StrongPass123!",
		Name:                  "FC L3",
		SubdomainPrefix:       "fcl3ag",
		DefaultWholesaleRatio: decimal.RequireFromString("1.2"),
		AllowedGroups:         nil,
		DefaultSubUserGroup:   "default",
		OperatorUserID:        l2User.Id,
		OperatorRole:          "agent",
	})
	require.ErrorAs(t, err, &valErr, "CreateChildAgentTx must reject DefaultSubUserGroup under empty ancestor group intersection")

	// UpdateAgentTxWithAffected on L2 updating DefaultSubUserGroup (both with existing AllowedGroups and with cleared AllowedGroups) MUST fail!
	defGroup := "default"
	_, _, _, err = UpdateAgentTxWithAffected(l2.ID, UpdateAgentParams{DefaultSubUserGroup: &defGroup})
	require.ErrorAs(t, err, &valErr, "UpdateAgentTxWithAffected must reject DefaultSubUserGroup under empty ancestor group intersection")

	emptyGroups := []string{}
	_, _, _, err = UpdateAgentTxWithAffected(l2.ID, UpdateAgentParams{
		AllowedGroups:       &emptyGroups,
		DefaultSubUserGroup: &defGroup,
	})
	require.ErrorAs(t, err, &valErr, "UpdateAgentTxWithAffected must reject DefaultSubUserGroup when child clears AllowedGroups under restricted parent")

	// P2-3: TransferParentChildAgentQuotaTx collision on peerIdemKey cleanly rolls back and returns ErrAgentIdempotencyConflict.
	collideClientKey := "peer-collide-test-0001"
	require.NoError(t, db.Create(&AgentLedger{
		IdempotencyKey:   BuildPeerIdemKey(collideClientKey),
		AgentID:          l2.ID,
		RelatedAgentID:   l1.ID,
		Type:             AgentLedgerTypeParentFund,
		Amount:           100,
		AgentQuotaBefore: 0,
		AgentQuotaAfter:  100,
		CreatedAt:        common.GetTimestamp(),
	}).Error)

	_, _, err = TransferParentChildAgentQuotaTx(l1.ID, l2.ID, "transfer", 200_000, collideClientKey, l1User.Id, "peer collide")
	assert.ErrorIs(t, err, ErrAgentIdempotencyConflict, "peerIdemKey collision must return ErrAgentIdempotencyConflict")

	// Verify wallet balances were rolled back cleanly (L1 still 1,000,000, L2 still 0).
	var l1After, l2After User
	require.NoError(t, db.Where("id = ?", l1User.Id).First(&l1After).Error)
	require.NoError(t, db.Where("id = ?", l2User.Id).First(&l2After).Error)
	assert.Equal(t, 1_000_000, l1After.Quota)
	assert.Equal(t, 0, l2After.Quota)
}

func TestAgentPendingOrderTTLWindowAndStaleCleanupOnCreate(t *testing.T) {
	for _, tc := range []struct {
		provider string
		wantTTL  int64
	}{
		{"epay", 7200},
		{" EPAY ", 7200},
		{"waffo", 7200},
		{"waffo_pancake", 7200},
		{"", 7200},
		{"stripe", 86400},
		{"STRIPE", 86400},
		{"creem", 86400},
		{"future_gateway", 86400},
	} {
		assert.Equal(t, tc.wantTTL, AgentPendingOrderTTLSeconds(tc.provider), "provider=%q", tc.provider)
	}

	db := setupAgentTestDB(t)
	require.NoError(t, db.AutoMigrate(&UserSubscription{}, &TopUp{}, &SubscriptionOrder{}, &Task{}, &Midjourney{}))
	prev := agent_setting.GetConfig()
	t.Cleanup(func() { agent_setting.SetConfig(prev) })
	agent_setting.SetConfig(agent_setting.Config{Enabled: true, RootDomain: "28.al", PrimaryDomain: "new.28.al"})

	now := common.GetTimestamp()

	// 1. User with a 3h-old Stripe pending top-up (within 24h TTL) is blocked,
	//    and an unknown provider 3h-old is also fail-closed blocked.
	stripeUser := &User{Username: "stripe_active_u", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 100, AffCode: "ST1", AuthVersion: 1}
	require.NoError(t, db.Create(stripeUser).Error)
	activeStripe := &TopUp{UserId: stripeUser.Id, TradeNo: "ST-ACTIVE-1", PaymentProvider: PaymentProviderStripe, CreateTime: now - 3*3600, Status: common.TopUpStatusPending}
	require.NoError(t, db.Create(activeStripe).Error)
	_, _, err := CreateAgentTx(CreateAgentParams{UserID: stripeUser.Id, Name: "StripeBlocked", SubdomainPrefix: "stripeblk"})
	assert.ErrorIs(t, err, ErrAgentUserHasPendingTopUp)

	unknownUser := &User{Username: "unknown_active_u", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 100, AffCode: "UN1", AuthVersion: 1}
	require.NoError(t, db.Create(unknownUser).Error)
	require.NoError(t, db.Create(&TopUp{UserId: unknownUser.Id, TradeNo: "UN-ACTIVE-1", PaymentProvider: "new_provider_x", CreateTime: now - 3*3600, Status: common.TopUpStatusPending}).Error)
	_, _, err = CreateAgentTx(CreateAgentParams{UserID: unknownUser.Id, Name: "UnknownBlocked", SubdomainPrefix: "unkblk"})
	assert.ErrorIs(t, err, ErrAgentUserHasPendingTopUp)

	// 2. Non-pending blocker (in-progress async task) takes precedence over active pending top-up.
	taskAndOrderUser := &User{Username: "task_order_u", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 100, AffCode: "TO1", AuthVersion: 1}
	require.NoError(t, db.Create(taskAndOrderUser).Error)
	require.NoError(t, db.Create(&TopUp{UserId: taskAndOrderUser.Id, TradeNo: "TO-PEND-1", PaymentProvider: PaymentProviderEpay, CreateTime: now - 60, Status: common.TopUpStatusPending}).Error)
	require.NoError(t, db.Create(&Task{TaskID: "task-blocking-1", UserId: taskAndOrderUser.Id, Status: TaskStatusInProgress}).Error)
	_, _, err = CreateAgentTx(CreateAgentParams{UserID: taskAndOrderUser.Id, Name: "TaskFirst", SubdomainPrefix: "taskfirst"})
	assert.ErrorIs(t, err, ErrAgentUserHasPendingTask)

	// 3. User with ONLY stale & malformed pending orders succeeds on CreateAgentTx,
	//    and stale pending orders are atomically marked expired without touching
	//    non-pending rows or other users' rows.
	staleUser := &User{Username: "stale_orders_u", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 200, AffCode: "SL1", AuthVersion: 1}
	otherUser := &User{Username: "other_orders_u", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 200, AffCode: "OT1", AuthVersion: 1}
	require.NoError(t, db.Create(staleUser).Error)
	require.NoError(t, db.Create(otherUser).Error)

	staleEpay := &TopUp{UserId: staleUser.Id, TradeNo: "STALE-EPAY-1", PaymentProvider: PaymentProviderEpay, CreateTime: now - 7200 - 10, Status: common.TopUpStatusPending}
	staleLegacy := &TopUp{UserId: staleUser.Id, TradeNo: "STALE-LEGACY-1", PaymentProvider: "", CreateTime: now - 7200 - 60, Status: common.TopUpStatusPending}
	malformedTopUp := &TopUp{UserId: staleUser.Id, TradeNo: "STALE-ZERO-1", PaymentProvider: PaymentProviderStripe, CreateTime: 0, Status: common.TopUpStatusPending}
	paidTopUp := &TopUp{UserId: staleUser.Id, TradeNo: "PAID-KEEP-1", PaymentProvider: PaymentProviderEpay, CreateTime: now - 10000, Status: common.TopUpStatusSuccess}
	otherUserStale := &TopUp{UserId: otherUser.Id, TradeNo: "OTHER-STALE-1", PaymentProvider: PaymentProviderEpay, CreateTime: now - 10000, Status: common.TopUpStatusPending}
	staleSubOrder := &SubscriptionOrder{UserId: staleUser.Id, PlanId: 1, TradeNo: "STALE-SUB-1", PaymentProvider: PaymentProviderStripe, CreateTime: now - 86400 - 10, Status: common.TopUpStatusPending}
	otherUserSubOrder := &SubscriptionOrder{UserId: otherUser.Id, PlanId: 1, TradeNo: "OTHER-SUB-1", PaymentProvider: PaymentProviderEpay, CreateTime: now - 10000, Status: common.TopUpStatusPending}
	for _, rec := range []any{staleEpay, staleLegacy, malformedTopUp, paidTopUp, otherUserStale, staleSubOrder, otherUserSubOrder} {
		require.NoError(t, db.Create(rec).Error)
	}

	createdAgent, _, err := CreateAgentTx(CreateAgentParams{
		UserID:                staleUser.Id,
		Name:                  "Stale Cleared Agent",
		SubdomainPrefix:       "staleclear",
		DefaultWholesaleRatio: decimal.RequireFromString("0.9"),
	})
	require.NoError(t, err)
	require.NotNil(t, createdAgent)

	// Verify staleUser's stale pending orders became expired, paid order unchanged, otherUser untouched, stripeUser active untouched.
	var gotTopUps []TopUp
	require.NoError(t, db.Where("trade_no IN ?", []string{"STALE-EPAY-1", "STALE-LEGACY-1", "STALE-ZERO-1", "PAID-KEEP-1", "OTHER-STALE-1", "ST-ACTIVE-1"}).Find(&gotTopUps).Error)
	statusByTradeNo := make(map[string]string, len(gotTopUps))
	for _, row := range gotTopUps {
		statusByTradeNo[row.TradeNo] = row.Status
	}
	assert.Equal(t, common.TopUpStatusExpired, statusByTradeNo["STALE-EPAY-1"])
	assert.Equal(t, common.TopUpStatusExpired, statusByTradeNo["STALE-LEGACY-1"])
	assert.Equal(t, common.TopUpStatusExpired, statusByTradeNo["STALE-ZERO-1"])
	assert.Equal(t, common.TopUpStatusSuccess, statusByTradeNo["PAID-KEEP-1"])
	assert.Equal(t, common.TopUpStatusPending, statusByTradeNo["OTHER-STALE-1"])
	assert.Equal(t, common.TopUpStatusPending, statusByTradeNo["ST-ACTIVE-1"])

	var gotSubOrders []SubscriptionOrder
	require.NoError(t, db.Where("trade_no IN ?", []string{"STALE-SUB-1", "OTHER-SUB-1"}).Find(&gotSubOrders).Error)
	subStatusByTradeNo := make(map[string]string, len(gotSubOrders))
	for _, row := range gotSubOrders {
		subStatusByTradeNo[row.TradeNo] = row.Status
	}
	assert.Equal(t, common.TopUpStatusExpired, subStatusByTradeNo["STALE-SUB-1"])
	assert.Equal(t, common.TopUpStatusPending, subStatusByTradeNo["OTHER-SUB-1"])

	// 4. Concurrency race (SQLite): AbandonAgentApplicationPendingOrdersTx vs concurrent RechargeEpay webhooks.
	require.NoError(t, db.AutoMigrate(&Log{}))
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:          true,
		RootDomain:       "28.al",
		PrimaryDomain:    "new.28.al",
		SelfApplyEnabled: true,
	})
	raceUserSQLite := &User{Username: "race_abandon_sqlite", Password: "h", Email: "racesq@28.al", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 100_000, AffCode: "RSQ1", AuthVersion: 1}
	require.NoError(t, db.Create(raceUserSQLite).Error)
	runAbandonVsWebhookConcurrencySuite(t, db, raceUserSQLite.Id, 100_000, "SQLITE-RACE")

	if pgDSN := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN")); pgDSN != "" {
		t.Run("postgres_simple_protocol", func(t *testing.T) {
			pgDB, err := gorm.Open(postgres.New(postgres.Config{
				DSN:                  pgDSN,
				PreferSimpleProtocol: true,
			}), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := pgDB.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(25)
			t.Cleanup(func() { _ = sqlDB.Close() })

			oldDB := DB
			oldLogDB := LOG_DB
			oldCfg := agent_setting.GetConfig()
			DB = pgDB
			LOG_DB = pgDB
			common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
			agent_setting.SetConfig(agent_setting.Config{
				Enabled:          true,
				RootDomain:       "28.al",
				PrimaryDomain:    "new.28.al",
				SelfApplyEnabled: true,
			})
			t.Cleanup(func() {
				DB = oldDB
				LOG_DB = oldLogDB
				common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
				agent_setting.SetConfig(oldCfg)
			})

			require.NoError(t, pgDB.AutoMigrate(
				&User{},
				&Log{},
				&SystemTask{},
				&UserSubscription{},
				&TopUp{},
				&SubscriptionOrder{},
				&Task{},
				&Midjourney{},
				&Agent{},
				&AgentSubUser{},
				&AgentPricingTemplate{},
				&AgentPriceRule{},
				&AgentLedger{},
				&AgentProfitRecord{},
				&AgentAuditLog{},
				&AgentApplication{},
			))

			pgNow := common.GetTimestamp()
			createPGUser := func(username, aff string) *User {
				u := &User{Username: username, Password: "h", Email: username + "@28.al", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 1000, AffCode: aff, AuthVersion: 1}
				require.NoError(t, pgDB.Create(u).Error)
				return u
			}

			// A: CreateAgentTx clears stale orders on PG.
			uCreate := createPGUser("pg_stale_create", "PGC1")
			uOther := createPGUser("pg_other_keep", "PGO1")
			require.NoError(t, pgDB.Create(&TopUp{UserId: uCreate.Id, TradeNo: "PG-STALE-TU-1", PaymentProvider: PaymentProviderEpay, CreateTime: pgNow - 7260, Status: common.TopUpStatusPending}).Error)
			require.NoError(t, pgDB.Create(&SubscriptionOrder{UserId: uCreate.Id, PlanId: 1, TradeNo: "PG-STALE-SO-1", PaymentProvider: PaymentProviderStripe, CreateTime: pgNow - 86460, Status: common.TopUpStatusPending}).Error)
			require.NoError(t, pgDB.Create(&TopUp{UserId: uOther.Id, TradeNo: "PG-OTHER-TU-1", PaymentProvider: PaymentProviderEpay, CreateTime: pgNow - 7260, Status: common.TopUpStatusPending}).Error)

			agCreate, _, err := CreateAgentTx(CreateAgentParams{
				UserID:                uCreate.Id,
				Name:                  "PG Create Agent",
				SubdomainPrefix:       "pgcreateag",
				DefaultWholesaleRatio: decimal.RequireFromString("0.9"),
			})
			require.NoError(t, err)
			require.NotNil(t, agCreate)

			var tuPG TopUp
			require.NoError(t, pgDB.Where("trade_no = ?", "PG-STALE-TU-1").First(&tuPG).Error)
			assert.Equal(t, common.TopUpStatusExpired, tuPG.Status)
			var soPG SubscriptionOrder
			require.NoError(t, pgDB.Where("trade_no = ?", "PG-STALE-SO-1").First(&soPG).Error)
			assert.Equal(t, common.TopUpStatusExpired, soPG.Status)
			var otherPG TopUp
			require.NoError(t, pgDB.Where("trade_no = ?", "PG-OTHER-TU-1").First(&otherPG).Error)
			assert.Equal(t, common.TopUpStatusPending, otherPG.Status)

			// B: ApproveAgentApplicationTx clears stale orders on PG.
			uApprove := createPGUser("pg_stale_approve", "PGA1")
			require.NoError(t, pgDB.Create(&TopUp{UserId: uApprove.Id, TradeNo: "PG-APP-STALE-1", PaymentProvider: PaymentProviderWaffo, CreateTime: pgNow - 7300, Status: common.TopUpStatusPending}).Error)
			appPG, err := SubmitAgentApplicationTx(SubmitAgentApplicationParams{
				UserID:        uApprove.Id,
				DesiredName:   "PG Approve Studio",
				DesiredPrefix: "pgapproveag",
				ContactInfo:   "tg:@pg",
			})
			require.NoError(t, err)
			_, err = ApproveAgentApplicationTx(ApproveAgentApplicationParams{
				ApplicationID:         appPG.ID,
				Name:                  "PG Approve Studio",
				SubdomainPrefix:       "pgapproveag",
				DefaultWholesaleRatio: decimal.RequireFromString("0.9"),
				ReviewerUserID:        1,
				ReviewerRole:          "root",
			})
			require.NoError(t, err)
			var appStalePG TopUp
			require.NoError(t, pgDB.Where("trade_no = ?", "PG-APP-STALE-1").First(&appStalePG).Error)
			assert.Equal(t, common.TopUpStatusExpired, appStalePG.Status)

			// C: Active pending orders block eligibility on PG, and AbandonAgentApplicationPendingOrdersTx atomically expires them.
			uAbandon := createPGUser("pg_abandon_u", "PGB1")
			require.NoError(t, pgDB.Create(&TopUp{UserId: uAbandon.Id, TradeNo: "PG-AB-ACTIVE-1", PaymentProvider: PaymentProviderEpay, CreateTime: pgNow - 120, Status: common.TopUpStatusPending}).Error)
			require.NoError(t, pgDB.Create(&SubscriptionOrder{UserId: uAbandon.Id, PlanId: 1, TradeNo: "PG-AB-SUB-1", PaymentProvider: PaymentProviderStripe, CreateTime: pgNow - 300, Status: common.TopUpStatusPending}).Error)
			require.NoError(t, pgDB.Create(&TopUp{UserId: uAbandon.Id, TradeNo: "PG-AB-PAID-1", PaymentProvider: PaymentProviderEpay, CreateTime: pgNow - 60, Status: common.TopUpStatusSuccess}).Error)

			eligPG, err := CheckAgentApplicationEligibility(uAbandon.Id)
			require.NoError(t, err)
			assert.False(t, eligPG.Eligible)
			assert.Equal(t, "PENDING_TOP_UP", eligPG.ReasonCode)
			assert.Equal(t, 1, eligPG.PendingTopUpCount)
			assert.Equal(t, 1, eligPG.PendingSubscriptionOrderCount)
			assert.True(t, eligPG.CanAbandonPendingOrders)

			abRes, err := AbandonAgentApplicationPendingOrdersTx(uAbandon.Id)
			require.NoError(t, err)
			assert.Equal(t, int64(1), abRes.ExpiredTopUps)
			assert.Equal(t, int64(1), abRes.ExpiredSubscriptionOrders)
			assert.Equal(t, []string{"PG-AB-ACTIVE-1"}, abRes.TopUpTradeNos)
			assert.Equal(t, []string{"PG-AB-SUB-1"}, abRes.SubscriptionOrderTradeNos)

			var paidPG TopUp
			require.NoError(t, pgDB.Where("trade_no = ?", "PG-AB-PAID-1").First(&paidPG).Error)
			assert.Equal(t, common.TopUpStatusSuccess, paidPG.Status)

			eligPGAfter, err := CheckAgentApplicationEligibility(uAbandon.Id)
			require.NoError(t, err)
			assert.True(t, eligPGAfter.Eligible)

			// D: Real PostgreSQL 16.9 concurrency race — 20 goroutines racing RechargeEpay webhooks vs AbandonAgentApplicationPendingOrdersTx.
			uRacePG := createPGUser("pg_race_abandon", "PGR1")
			runAbandonVsWebhookConcurrencySuite(t, pgDB, uRacePG.Id, 1000, "PG-RACE")
		})
	}
}

// runAbandonVsWebhookConcurrencySuite races 10 concurrent RechargeEpay webhooks
// against 10 concurrent AbandonAgentApplicationPendingOrdersTx calls (20 goroutines total)
// on the same user's pending orders and verifies:
//   - 0 deadlocks / unexpected DB errors
//   - exact conservation: every order ends strictly 'success' (credited once) OR 'expired' (uncredited)
//   - audited TopUpTradeNos strictly equals the exact set of expired orders (zero paid trade_no leakage)
func runAbandonVsWebhookConcurrencySuite(t *testing.T, db *gorm.DB, userID int, initialQuota int, prefix string) {
	t.Helper()
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500_000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	const totalOrders = 20
	const webhookWorkers = 10
	const abandonWorkers = 10

	now := common.GetTimestamp()
	allTradeNos := make([]string, totalOrders)
	for i := range totalOrders {
		tradeNo := fmt.Sprintf("%s-%02d", prefix, i)
		allTradeNos[i] = tradeNo
		require.NoError(t, db.Create(&TopUp{
			UserId:          userID,
			Amount:          1,
			Money:           1.0,
			TradeNo:         tradeNo,
			PaymentMethod:   "alipay",
			PaymentProvider: PaymentProviderEpay,
			CreateTime:      now - 30,
			Status:          common.TopUpStatusPending,
		}).Error)
	}

	startCh := make(chan struct{})
	var (
		wg                   sync.WaitGroup
		mu                   sync.Mutex
		unexpectedErrs       []error
		webhookSuccessOrders = make(map[string]int)
		abandonedTradeNos    = make(map[string]int)
		totalAbandonedCount  int64
	)

	// 10 webhook goroutines each attempt to complete a distinct pending order (top_ups FOR UPDATE -> users UPDATE).
	for i := range webhookWorkers {
		tradeNo := allTradeNos[i*2]
		wg.Go(func() {
			<-startCh
			alreadyDone, err := RechargeEpay(tradeNo, "alipay", "127.0.0.1")
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if !errors.Is(err, ErrTopUpStatusInvalid) {
					unexpectedErrs = append(unexpectedErrs, fmt.Errorf("webhook %s: %w", tradeNo, err))
				}
				return
			}
			if !alreadyDone {
				webhookSuccessOrders[tradeNo]++
			}
		})
	}

	// 10 abandon goroutines concurrently expire pending orders for the same user.
	for range abandonWorkers {
		wg.Go(func() {
			<-startCh
			res, err := AbandonAgentApplicationPendingOrdersTx(userID)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				unexpectedErrs = append(unexpectedErrs, fmt.Errorf("abandon: %w", err))
				return
			}
			totalAbandonedCount += res.ExpiredTopUps
			for _, tn := range res.TopUpTradeNos {
				abandonedTradeNos[tn]++
			}
		})
	}

	close(startCh)
	wg.Wait()

	require.Empty(t, unexpectedErrs, "concurrent abandon vs webhook must have zero deadlocks or unexpected errors")

	var rows []TopUp
	require.NoError(t, db.Where("trade_no IN ?", allTradeNos).Find(&rows).Error)
	require.Len(t, rows, totalOrders)

	dbSuccessSet := make(map[string]bool)
	dbExpiredSet := make(map[string]bool)
	for _, r := range rows {
		switch r.Status {
		case common.TopUpStatusSuccess:
			dbSuccessSet[r.TradeNo] = true
		case common.TopUpStatusExpired:
			dbExpiredSet[r.TradeNo] = true
		default:
			t.Fatalf("order %s ended in unexpected status %q", r.TradeNo, r.Status)
		}
	}

	// Exact conservation of order statuses and counts.
	assert.Equal(t, totalOrders, len(dbSuccessSet)+len(dbExpiredSet))
	assert.Equal(t, len(dbSuccessSet), len(webhookSuccessOrders))
	for tn, cnt := range webhookSuccessOrders {
		assert.Equal(t, 1, cnt, "order %s must be credited at most once", tn)
		assert.True(t, dbSuccessSet[tn], "webhook-credited order %s must have DB status=success", tn)
	}

	// Exact quota conservation on user wallet.
	var userAfter User
	require.NoError(t, db.Where("id = ?", userID).First(&userAfter).Error)
	expectedQuota := initialQuota + len(dbSuccessSet)*int(common.QuotaPerUnit)
	assert.Equal(t, expectedQuota, userAfter.Quota, "user wallet quota must equal initial + exact credited orders")

	// Exact audit trade_no fidelity (P2-1): abandonedTradeNos == dbExpiredSet, zero overlap with paid orders, zero duplicates.
	assert.Equal(t, int64(len(dbExpiredSet)), totalAbandonedCount)
	assert.Len(t, abandonedTradeNos, len(dbExpiredSet))
	for tn, cnt := range abandonedTradeNos {
		assert.Equal(t, 1, cnt, "expired order %s must appear in exactly one abandon audit result", tn)
		assert.True(t, dbExpiredSet[tn], "audited trade_no %s must actually be expired in DB", tn)
		assert.False(t, dbSuccessSet[tn], "paid trade_no %s must NEVER leak into abandoned audit list", tn)
	}
}
