package model

import (
	"context"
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

	// P0-5: reject user with pending top-up order.
	topUser := &User{Username: "pending_top_u", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 100, AffCode: "TOP1", AuthVersion: 1}
	require.NoError(t, db.Create(topUser).Error)
	require.NoError(t, db.Create(&TopUp{UserId: topUser.Id, TradeNo: "PEND-001", Status: common.TopUpStatusPending}).Error)
	_, _, err = CreateAgentTx(CreateAgentParams{UserID: topUser.Id, Name: "Top", SubdomainPrefix: "topag"})
	assert.ErrorIs(t, err, ErrAgentUserHasPendingTopUp)

	// P0-5: reject user with pending subscription order.
	subOrderUser := &User{Username: "pending_sub_order_u", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 100, AffCode: "SO1", AuthVersion: 1}
	require.NoError(t, db.Create(subOrderUser).Error)
	require.NoError(t, db.Create(&SubscriptionOrder{UserId: subOrderUser.Id, PlanId: 1, TradeNo: "SUB-PEND-001", Status: common.TopUpStatusPending}).Error)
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
