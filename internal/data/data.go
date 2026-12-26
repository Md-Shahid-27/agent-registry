// Package data owns the GORM PostgreSQL connection and shared audit writer
// for the v2 Agent Registry modules.
package data

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// AuditRow maps directly to the registry_v2_audit table.
type AuditRow struct {
	ID         int64     `gorm:"column:id;primaryKey;autoIncrement"`
	EntityType string    `gorm:"column:entity_type;not null"`
	EntityID   string    `gorm:"column:entity_id;not null"`
	AgentID    *string   `gorm:"column:agent_id"`
	Action     string    `gorm:"column:action;not null"`
	Actor      string    `gorm:"column:actor;not null"`
	CreatedAt  time.Time `gorm:"column:created_at;autoCreateTime"`
}

func (AuditRow) TableName() string {
	return "registry_v2_audit"
}

// OpenGORMFromPool attaches GORM to an existing pgxpool.Pool so v1 and v2
// share one connection budget, one readiness check, and one pool lifecycle.
func OpenGORMFromPool(ctx context.Context, pool *pgxpool.Pool) (*gorm.DB, func(), error) {
	if pool == nil {
		return nil, nil, fmt.Errorf("data: pgxpool must not be nil")
	}

	sqlDB := stdlib.OpenDBFromPool(pool)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{
		Logger:                 logger.Default.LogMode(logger.Silent),
		SkipDefaultTransaction: true,
		PrepareStmt:            false, // OpenDBFromPool uses MaxIdleConns(0); rely on pgx's statement cache.
	})
	if err != nil {
		_ = sqlDB.Close()
		return nil, nil, fmt.Errorf("data: failed to initialize gorm over shared pool")
	}

	verifyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := VerifyV2Schema(verifyCtx, db); err != nil {
		_ = sqlDB.Close()
		return nil, nil, err
	}

	// Closing sqlDB releases the stdlib wrapper without closing the underlying pgxpool.
	cleanup := func() {
		_ = sqlDB.Close()
	}
	return db, cleanup, nil
}

// VerifyV2Schema checks that required migration 004 tables exist and are readable.
func VerifyV2Schema(ctx context.Context, db *gorm.DB) error {
	var dummy int
	err := db.WithContext(ctx).Raw("SELECT 1 FROM brains, registry_v2_audit LIMIT 0").Scan(&dummy).Error
	if err != nil {
		return fmt.Errorf("data: verify v2 schema failed (run migration 004_agent_registry_v2.sql)")
	}
	return nil
}

// WriteAudit inserts one row into registry_v2_audit inside the caller's transaction.
// agentID may be empty for resources not owned by an agent (brain, config).
func WriteAudit(tx *gorm.DB, entityType string, entityID string, agentID string, action string, actor string) error {
	row := AuditRow{
		EntityType: entityType,
		EntityID:   entityID,
		Action:     action,
		Actor:      actor,
	}
	if agentID != "" {
		id := agentID
		row.AgentID = &id
	}
	return tx.Create(&row).Error
}
