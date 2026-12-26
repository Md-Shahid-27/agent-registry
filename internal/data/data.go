// Package data owns the GORM PostgreSQL connection and shared audit writer
// for the v2 Agent Registry modules.
package data

import (
	"fmt"
	"strings"
	"time"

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

// OpenGORM connects to PostgreSQL using GORM and configures the pool.
func OpenGORM(databaseURL string, maxConns int32, minConns int32, maxLifetime time.Duration, maxIdleTime time.Duration) (*gorm.DB, func(), error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, nil, fmt.Errorf("data: database URL must not be empty")
	}

	db, err := gorm.Open(postgres.Open(databaseURL), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		// Never include databaseURL in error messages.
		return nil, nil, fmt.Errorf("data: failed to open postgres with gorm")
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, nil, fmt.Errorf("data: failed to access sql.DB from gorm")
	}
	if maxConns > 0 {
		sqlDB.SetMaxOpenConns(int(maxConns))
	}
	if minConns > 0 {
		sqlDB.SetMaxIdleConns(int(minConns))
	}
	if maxLifetime > 0 {
		sqlDB.SetConnMaxLifetime(maxLifetime)
	}
	if maxIdleTime > 0 {
		sqlDB.SetConnMaxIdleTime(maxIdleTime)
	}

	cleanup := func() {
		_ = sqlDB.Close()
	}
	return db, cleanup, nil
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
