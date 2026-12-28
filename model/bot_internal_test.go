package model

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestBotInternalMigrationIdempotencyAndThreeDB(t *testing.T) {
	runSuite := func(t *testing.T, db *gorm.DB, dbType common.DatabaseType, alterCount *atomic.Int32) {
		t.Helper()
		oldDB := DB
		oldRedis := common.RedisEnabled
		oldMainType := common.MainDatabaseType()
		oldCfg := agent_setting.GetConfig()
		DB = db
		common.RedisEnabled = false
		common.SetMainDatabaseType(dbType)
		initCol()
		agent_setting.SetConfig(agent_setting.Config{
			Enabled:       true,
			RootDomain:    "28.al",
			PrimaryDomain: "new.28.al",
		})
		t.Cleanup(func() {
			DB = oldDB
			common.RedisEnabled = oldRedis
			common.SetMainDatabaseType(oldMainType)
			initCol()
			agent_setting.SetConfig(oldCfg)
		})

		// Simulate pre-PR#12 database state (users + agent tables, WITHOUT bot_internal_quota_ops).
		require.NoError(t, db.AutoMigrate(
			&User{},
			&UserSession{},
			&SystemTask{},
			&Agent{},
			&AgentSubUser{},
			&AgentPricingTemplate{},
			&AgentPriceRule{},
			&AgentLedger{},
			&AgentProfitRecord{},
			&AgentAuditLog{},
			&AgentApplication{},
		))
		_ = db.Migrator().DropTable(&BotInternalQuotaOp{})
		require.False(t, db.Migrator().HasTable(&BotInternalQuotaOp{}))

		// Seed existing legacy main_user and L1 agent before upgrading.
		suffix := fmt.Sprintf("%d", common.GetTimestamp())
		mainUser := User{
			Username:    "bot_upg_u_" + suffix,
			Password:    "StrongPass123!",
			Email:       "bot_upg_" + suffix + "@example.com",
			DisplayName: "Bot Upgrade Main",
			Role:        common.RoleCommonUser,
			Status:      common.UserStatusEnabled,
			Group:       "default",
			Quota:       1_000_000,
			AffCode:     common.GetRandomString(6),
		}
		require.NoError(t, db.Create(&mainUser).Error)

		l1Agent, l1User, err := CreateAgentTx(CreateAgentParams{
			Username:              "bot_upg_l1_" + suffix,
			Password:              "StrongPass123!",
			Name:                  "Bot Upg L1 " + suffix,
			SubdomainPrefix:       "botupg" + common.GetRandomString(6),
			DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
		})
		require.NoError(t, err)

		// Pass 1: upgrade migration creates bot_internal_quota_ops + indexes.
		require.NoError(t, migrateAgentTables())
		assert.True(t, db.Migrator().HasTable(&BotInternalQuotaOp{}))
		assert.True(t, db.Migrator().HasIndex(&BotInternalQuotaOp{}, "uk_biq_idempotency_key"))

		// Pass 2: idempotency — MUST issue zero ALTER TABLE statements.
		alterCount.Store(0)
		require.NoError(t, migrateAgentTables())
		assert.Zero(t, alterCount.Load(), "second migrateAgentTables pass must issue 0 ALTER TABLE statements on %s", dbType)

		// Verify basic grant + idempotent replay on main_user.
		res1, err := AdjustBotInternalWalletTx(BotInternalAdjustParams{
			UserID:         mainUser.Id,
			Action:         BotWalletActionGrant,
			Quota:          250_000,
			IdempotencyKey: "upg_main_grant_" + suffix,
			Source:         "telegram",
			Remark:         "upgrade verify",
		})
		require.NoError(t, err)
		assert.False(t, res1.IdempotentReplay)
		assert.Equal(t, int64(1_000_000), res1.BeforeQuota)
		assert.Equal(t, int64(1_250_000), res1.AfterQuota)
		assert.Equal(t, int64(250_000), res1.DeltaQuota)

		res1Replay, err := AdjustBotInternalWalletTx(BotInternalAdjustParams{
			UserID:         mainUser.Id,
			Action:         BotWalletActionGrant,
			Quota:          250_000,
			IdempotencyKey: "upg_main_grant_" + suffix,
			Source:         "telegram",
		})
		require.NoError(t, err)
		assert.True(t, res1Replay.IdempotentReplay)
		assert.Equal(t, res1.OperationID, res1Replay.OperationID)

		// 20-way concurrent same-key race on L1 agent (proves PG 25P02-safe rollback & single credit).
		sameKey := "race_same_l1_" + suffix
		const workers = 20
		var wg sync.WaitGroup
		var createdCount atomic.Int32
		var replayCount atomic.Int32
		var errCount atomic.Int32
		startCh := make(chan struct{})
		for range workers {
			wg.Go(func() {
				<-startCh
				r, callErr := AdjustBotInternalWalletTx(BotInternalAdjustParams{
					UserID:         l1User.Id,
					Action:         BotWalletActionGrant,
					Quota:          500_000,
					IdempotencyKey: sameKey,
					Source:         "telegram",
				})
				if callErr != nil {
					errCount.Add(1)
					return
				}
				if r.IdempotentReplay {
					replayCount.Add(1)
				} else {
					createdCount.Add(1)
				}
			})
		}
		close(startCh)
		wg.Wait()

		assert.Zero(t, errCount.Load(), "concurrent same-key requests must not fail with 25P02 or DB errors")
		assert.Equal(t, int32(1), createdCount.Load())
		assert.Equal(t, int32(workers-1), replayCount.Load())

		var reloadedL1 User
		require.NoError(t, db.First(&reloadedL1, l1User.Id).Error)
		assert.Equal(t, 500_000, reloadedL1.Quota)

		// Cross-user concurrent same-key race (directly triggers unique constraint violation
		// inside tx.Create on PostgreSQL when locking two distinct user rows!).
		crossKey := "race_cross_user_" + suffix
		var crossOK atomic.Int32
		var crossConflict atomic.Int32
		var crossUnexpected atomic.Int32
		crossStart := make(chan struct{})
		for _, targetID := range []int{mainUser.Id, l1User.Id} {
			uid := targetID
			wg.Go(func() {
				<-crossStart
				_, callErr := AdjustBotInternalWalletTx(BotInternalAdjustParams{
					UserID:         uid,
					Action:         BotWalletActionGrant,
					Quota:          100_000,
					IdempotencyKey: crossKey,
					Source:         "ops",
				})
				if callErr == nil {
					crossOK.Add(1)
					return
				}
				var botErr *BotInternalError
				if errors.As(callErr, &botErr) && botErr.HTTPStatus == http.StatusConflict && botErr.Code == BotCodeIdempotencyConflict {
					crossConflict.Add(1)
					return
				}
				crossUnexpected.Add(1)
			})
		}
		close(crossStart)
		wg.Wait()
		assert.Zero(t, crossUnexpected.Load(), "cross-user unique conflict must roll back cleanly without PG 25P02")
		assert.Equal(t, int32(1), crossOK.Load())
		assert.Equal(t, int32(1), crossConflict.Load())

		// Verify total sum across mainUser and l1User increased by exactly 100_000 (not 200_000!).
		var uMainAfter, uL1After User
		require.NoError(t, db.First(&uMainAfter, mainUser.Id).Error)
		require.NoError(t, db.First(&uL1After, l1User.Id).Error)
		assert.Equal(t, 1_250_000+500_000+100_000, uMainAfter.Quota+uL1After.Quota)

		// 20-way concurrent mixed-key grant/deduct race on L1 agent.
		l1StartQuota := int64(uL1After.Quota)
		mixStart := make(chan struct{})
		var mixErrCount atomic.Int32
		for i := range workers {
			idx := i
			wg.Go(func() {
				<-mixStart
				act := BotWalletActionGrant
				amt := int64(40_000)
				if idx%2 == 1 {
					act = BotWalletActionDeduct
					amt = 15_000
				}
				_, callErr := AdjustBotInternalWalletTx(BotInternalAdjustParams{
					UserID:         l1User.Id,
					Action:         act,
					Quota:          amt,
					IdempotencyKey: fmt.Sprintf("race_mix_%s_%02d", suffix, idx),
					Source:         "ops",
				})
				if callErr != nil {
					mixErrCount.Add(1)
				}
			})
		}
		close(mixStart)
		wg.Wait()
		assert.Zero(t, mixErrCount.Load())

		expectedNet := int64(10*40_000 - 10*15_000)
		var finalL1 User
		require.NoError(t, db.First(&finalL1, l1User.Id).Error)
		assert.Equal(t, l1StartQuota+expectedNet, int64(finalL1.Quota))

		// Verify L1 agent ledger conservation matches users.quota exactly.
		var ledgerNet int64
		require.NoError(t, db.Model(&AgentLedger{}).
			Where("agent_id = ?", l1Agent.ID).
			Select(
				"COALESCE(SUM(CASE WHEN type IN (?, ?) THEN amount ELSE 0 END), 0) - COALESCE(SUM(CASE WHEN type = ? THEN amount ELSE 0 END), 0)",
				AgentLedgerTypeInitBalance, AgentLedgerTypePlatformFund, AgentLedgerTypePlatformDeduct,
			).
			Scan(&ledgerNet).Error)
		assert.Equal(t, int64(finalL1.Quota), ledgerNet, "L1 agent_ledger net funded must equal final wallet quota")
	}

	t.Run("sqlite_upgrade_and_concurrency", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "bot_internal_upgrade.db")
		var alterCount atomic.Int32
		db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{
			Logger: &alterCountingLogger{alters: &alterCount},
		})
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
		runSuite(t, db, common.DatabaseTypeSQLite, &alterCount)
	})

	if pgDSN := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN")); pgDSN != "" {
		t.Run("postgres_simple_protocol_upgrade_and_concurrency", func(t *testing.T) {
			var alterCount atomic.Int32
			db, err := gorm.Open(postgres.New(postgres.Config{
				DSN:                  pgDSN,
				PreferSimpleProtocol: true,
			}), &gorm.Config{
				Logger: &alterCountingLogger{alters: &alterCount},
			})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			runSuite(t, db, common.DatabaseTypePostgreSQL, &alterCount)
		})
	}

	if mysqlDSN := strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN")); mysqlDSN != "" {
		t.Run("mysql_upgrade_and_concurrency", func(t *testing.T) {
			var alterCount atomic.Int32
			db, err := gorm.Open(mysql.Open(mysqlDSN), &gorm.Config{
				Logger: &alterCountingLogger{alters: &alterCount},
			})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			runSuite(t, db, common.DatabaseTypeMySQL, &alterCount)
		})
	}
}

func TestBotInternalRedisDeltaSyncAndReminderRearm(t *testing.T) {
	setupAgentTestDB(t)
	server := useUserCacheMiniRedis(t)

	oldThreshold := common.QuotaRemindThreshold
	common.QuotaRemindThreshold = 1_200_000
	t.Cleanup(func() { common.QuotaRemindThreshold = oldThreshold })

	hitUser := User{
		Username:    "bot_redis_hit",
		Password:    "StrongPass123!",
		Email:       "bot_redis_hit@example.com",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		Quota:       1_000_000,
		AuthVersion: 1,
		AffCode:     common.GetRandomString(6),
	}
	require.NoError(t, DB.Create(&hitUser).Error)
	require.NoError(t, populateUserCache(hitUser))

	// Simulate an in-flight relay reservation of 200,000 in Redis (DB still 1,000,000).
	reserveRes, err := cacheTryReserveUserQuota(hitUser.Id, 200_000)
	require.NoError(t, err)
	require.Equal(t, cacheQuotaOK, reserveRes)
	cachedBefore, err := cacheGetUserBase(hitUser.Id)
	require.NoError(t, err)
	require.Equal(t, 800_000, cachedBefore.Quota)

	// Mark low-balance reminder latch before top-up.
	claimed, err := ClaimWalletQuotaReminder(hitUser.Id, true)
	require.NoError(t, err)
	require.True(t, claimed)
	require.True(t, server.Exists(quotaReminderKey(hitUser.Id)))

	// Grant +500,000 -> DB becomes 1,500,000; Redis MUST become 800,000 + 500,000 = 1,300,000
	// (preserving the 200,000 in-flight reservation and keeping CacheMAC valid!).
	grantRes, err := AdjustBotInternalWalletTx(BotInternalAdjustParams{
		UserID:         hitUser.Id,
		Action:         BotWalletActionGrant,
		Quota:          500_000,
		IdempotencyKey: "redis_hit_grant_001",
		Source:         "telegram",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1_500_000), grantRes.AfterQuota)

	cachedAfterGrant, err := cacheGetUserBase(hitUser.Id)
	require.NoError(t, err, "CacheMAC must remain valid after HINCRBY delta sync")
	assert.Equal(t, 1_300_000, cachedAfterGrant.Quota, "in-flight reservation must be preserved")
	assert.False(t, server.Exists(quotaReminderKey(hitUser.Id)), "low-balance reminder latch must be rearmed after recovery")

	// Replay the same idempotency key MUST NOT apply HINCRBY a second time.
	replayRes, err := AdjustBotInternalWalletTx(BotInternalAdjustParams{
		UserID:         hitUser.Id,
		Action:         BotWalletActionGrant,
		Quota:          500_000,
		IdempotencyKey: "redis_hit_grant_001",
		Source:         "telegram",
	})
	require.NoError(t, err)
	assert.True(t, replayRes.IdempotentReplay)
	cachedAfterReplay, err := cacheGetUserBase(hitUser.Id)
	require.NoError(t, err)
	assert.Equal(t, 1_300_000, cachedAfterReplay.Quota)

	// Deduct -300,000 -> DB 1,200,000, Redis 1,000,000.
	_, err = AdjustBotInternalWalletTx(BotInternalAdjustParams{
		UserID:         hitUser.Id,
		Action:         BotWalletActionDeduct,
		Quota:          300_000,
		IdempotencyKey: "redis_hit_deduct_001",
		Source:         "ops",
	})
	require.NoError(t, err)
	cachedAfterDeduct, err := cacheGetUserBase(hitUser.Id)
	require.NoError(t, err)
	assert.Equal(t, 1_000_000, cachedAfterDeduct.Quota)

	// Set to 2,000,000 (delta +800,000) -> DB 2,000,000, Redis 1,800,000.
	_, err = AdjustBotInternalWalletTx(BotInternalAdjustParams{
		UserID:         hitUser.Id,
		Action:         BotWalletActionSet,
		Quota:          2_000_000,
		IdempotencyKey: "redis_hit_set_001",
		Source:         "ops",
	})
	require.NoError(t, err)
	cachedAfterSet, err := cacheGetUserBase(hitUser.Id)
	require.NoError(t, err)
	assert.Equal(t, 1_800_000, cachedAfterSet.Quota)

	// Cache MISS user: must NOT create a partial Redis hash.
	missUser := User{
		Username:    "bot_redis_miss",
		Password:    "StrongPass123!",
		Email:       "bot_redis_miss@example.com",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		Quota:       400_000,
		AuthVersion: 1,
		AffCode:     common.GetRandomString(6),
	}
	require.NoError(t, DB.Create(&missUser).Error)
	require.False(t, server.Exists(getUserCacheKey(missUser.Id)))

	_, err = AdjustBotInternalWalletTx(BotInternalAdjustParams{
		UserID:         missUser.Id,
		Action:         BotWalletActionGrant,
		Quota:          100_000,
		IdempotencyKey: "redis_miss_grant_001",
		Source:         "telegram",
	})
	require.NoError(t, err)
	assert.False(t, server.Exists(getUserCacheKey(missUser.Id)), "cache miss must never create a partial Redis hash")
}

func TestBotInternalConcurrentApproveApplicationLinearization(t *testing.T) {
	runLinearization := func(t *testing.T, db *gorm.DB, dbType common.DatabaseType, rounds int) {
		t.Helper()
		oldDB := DB
		oldRedis := common.RedisEnabled
		oldMainType := common.MainDatabaseType()
		oldCfg := agent_setting.GetConfig()
		DB = db
		common.RedisEnabled = false
		common.SetMainDatabaseType(dbType)
		initCol()
		agent_setting.SetConfig(agent_setting.Config{
			Enabled:          true,
			RootDomain:       "28.al",
			PrimaryDomain:    "new.28.al",
			SelfApplyEnabled: true,
		})
		t.Cleanup(func() {
			DB = oldDB
			common.RedisEnabled = oldRedis
			common.SetMainDatabaseType(oldMainType)
			initCol()
			agent_setting.SetConfig(oldCfg)
		})

		require.NoError(t, db.AutoMigrate(&User{}, &UserSession{}, &SystemTask{}))
		require.NoError(t, migrateAgentTables())

		tag := strings.ToLower(common.GetRandomString(5))
		for round := range rounds {
			applicant := User{
				Username: fmt.Sprintf("bot_lin_%s_%d", tag, round),
				Password: "StrongPass123!",
				Email:    fmt.Sprintf("bot_lin_%s_%d@example.com", tag, round),
				Role:     common.RoleCommonUser,
				Status:   common.UserStatusEnabled,
				Group:    "default",
				Quota:    500_000,
				AffCode:  common.GetRandomString(6),
			}
			require.NoError(t, DB.Create(&applicant).Error)

			app, err := SubmitAgentApplicationTx(SubmitAgentApplicationParams{
				UserID:        applicant.Id,
				DesiredName:   fmt.Sprintf("Lin Agent %s %d", tag, round),
				DesiredPrefix: fmt.Sprintf("lin%s%d", tag, round),
				ContactInfo:   "tg:@linagent",
				ApplyReason:   "testing concurrent linearization",
			})
			require.NoError(t, err)

			var wg sync.WaitGroup
			var approveErr, botErr error
			var approveRes *ApproveAgentApplicationResult
			startCh := make(chan struct{})

			wg.Go(func() {
				<-startCh
				approveRes, approveErr = ApproveAgentApplicationTx(ApproveAgentApplicationParams{
					ApplicationID:         app.ID,
					Name:                  fmt.Sprintf("Lin Agent %s %d", tag, round),
					SubdomainPrefix:       fmt.Sprintf("lin%s%d", tag, round),
					ReviewerUserID:        1,
					ReviewerRole:          "root",
					DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
					InitialFundQuota:      200_000,
					IdempotencyKey:        fmt.Sprintf("approve_init_%s_%d", tag, round),
				})
			})
			wg.Go(func() {
				<-startCh
				_, botErr = AdjustBotInternalWalletTx(BotInternalAdjustParams{
					UserID:         applicant.Id,
					Action:         BotWalletActionGrant,
					Quota:          300_000,
					IdempotencyKey: fmt.Sprintf("bot_lin_grant_%s_%d", tag, round),
					Source:         "telegram",
				})
			})
			close(startCh)
			wg.Wait()

			require.NoError(t, approveErr)
			require.NoError(t, botErr)
			require.NotNil(t, approveRes)
			require.NotNil(t, approveRes.Agent)
			approvedAgent := approveRes.Agent

			var finalUser User
			require.NoError(t, DB.First(&finalUser, applicant.Id).Error)
			assert.Equal(t, 1_000_000, finalUser.Quota, "round %d total quota must equal 500k + 200k + 300k", round)

			var ledgerNet int64
			require.NoError(t, DB.Model(&AgentLedger{}).
				Where("agent_id = ?", approvedAgent.ID).
				Select(
					"COALESCE(SUM(CASE WHEN type IN (?, ?) THEN amount ELSE 0 END), 0) - COALESCE(SUM(CASE WHEN type = ? THEN amount ELSE 0 END), 0)",
					AgentLedgerTypeInitBalance, AgentLedgerTypePlatformFund, AgentLedgerTypePlatformDeduct,
				).
				Scan(&ledgerNet).Error)
			assert.Equal(t, int64(finalUser.Quota), ledgerNet, "round %d agent ledger conservation Diff must be 0", round)
		}
	}

	t.Run("sqlite", func(t *testing.T) {
		db := setupAgentTestDB(t)
		runLinearization(t, db, common.DatabaseTypeSQLite, 5)
	})

	if pgDSN := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN")); pgDSN != "" {
		t.Run("postgres_simple_protocol", func(t *testing.T) {
			db, err := gorm.Open(postgres.New(postgres.Config{
				DSN:                  pgDSN,
				PreferSimpleProtocol: true,
			}), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			runLinearization(t, db, common.DatabaseTypePostgreSQL, 8)
		})
	}
}

func TestBotInternalSoftDeletedReplayAndLedgerKeyDisjoint(t *testing.T) {
	setupAgentTestDB(t)

	// P2-1: botAgentLedgerIdemKey unconditionally hashes to 75-char "bot:sha256:<64-hex>"
	k1 := botAgentLedgerIdemKey("order_0001")
	k2 := botAgentLedgerIdemKey("sha256:order_0001")
	assert.Len(t, k1, 75)
	assert.True(t, strings.HasPrefix(k1, "bot:sha256:"))
	assert.NotEqual(t, k1, k2)

	// P2-1: soft-deleted user idempotent replay returns original committed result (200 replay),
	// conflicting params return 409 IDEMPOTENCY_CONFLICT, and new key returns 404 USER_NOT_FOUND.
	u := User{
		Username: "softdel_replay_u",
		Password: "StrongPass123!",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
		Quota:    200_000,
		AffCode:  common.GetRandomString(6),
	}
	require.NoError(t, DB.Create(&u).Error)

	orig, err := AdjustBotInternalWalletTx(BotInternalAdjustParams{
		UserID:         u.Id,
		Action:         BotWalletActionGrant,
		Quota:          100_000,
		IdempotencyKey: "softdel_idem_key_01",
		Source:         "telegram",
	})
	require.NoError(t, err)
	assert.False(t, orig.IdempotentReplay)
	assert.Equal(t, int64(300_000), orig.AfterQuota)

	require.NoError(t, DB.Delete(&u).Error)

	// Replay same key + same params after soft-delete -> 200 idempotent_replay: true.
	replayed, err := AdjustBotInternalWalletTx(BotInternalAdjustParams{
		UserID:         u.Id,
		Action:         BotWalletActionGrant,
		Quota:          100_000,
		IdempotencyKey: "softdel_idem_key_01",
		Source:         "telegram",
	})
	require.NoError(t, err)
	assert.True(t, replayed.IdempotentReplay)
	assert.Equal(t, orig.OperationID, replayed.OperationID)
	assert.Equal(t, "softdel_replay_u", replayed.Username)

	// Replay same key + different params after soft-delete -> 409 IDEMPOTENCY_CONFLICT.
	_, err = AdjustBotInternalWalletTx(BotInternalAdjustParams{
		UserID:         u.Id,
		Action:         BotWalletActionGrant,
		Quota:          999_999,
		IdempotencyKey: "softdel_idem_key_01",
		Source:         "telegram",
	})
	var conflictErr *BotInternalError
	require.ErrorAs(t, err, &conflictErr)
	assert.Equal(t, http.StatusConflict, conflictErr.HTTPStatus)
	assert.Equal(t, BotCodeIdempotencyConflict, conflictErr.Code)

	// New idempotency key for soft-deleted user -> 404 USER_NOT_FOUND.
	_, err = AdjustBotInternalWalletTx(BotInternalAdjustParams{
		UserID:         u.Id,
		Action:         BotWalletActionGrant,
		Quota:          50_000,
		IdempotencyKey: "softdel_idem_key_02",
		Source:         "telegram",
	})
	var notFoundErr *BotInternalError
	require.ErrorAs(t, err, &notFoundErr)
	assert.Equal(t, http.StatusNotFound, notFoundErr.HTTPStatus)
	assert.Equal(t, BotCodeUserNotFound, notFoundErr.Code)
}
