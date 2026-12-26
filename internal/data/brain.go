package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Md-Shahid-27/agent-registry/internal/biz"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const pgErrUniqueViolation = "23505"

// BrainModel maps to the brains table.
type BrainModel struct {
	ID             string    `gorm:"column:id;primaryKey;default:gen_random_uuid()"`
	Name           string    `gorm:"column:name;not null"`
	Provider       string    `gorm:"column:provider;not null"`
	ModelName      string    `gorm:"column:model_name;not null"`
	CurlTemplate   string    `gorm:"column:curl_template;not null"`
	EndpointURL    string    `gorm:"column:endpoint_url;not null"`
	HTTPMethod     string    `gorm:"column:http_method;not null"`
	HeadersJSON    string    `gorm:"column:headers_json;type:jsonb;not null"`
	AuthKeyRef     string    `gorm:"column:auth_key_ref;not null"`
	DefaultParams  string    `gorm:"column:default_params;type:jsonb;not null"`
	TimeoutSeconds int32     `gorm:"column:timeout_seconds;not null"`
	Discarded      string    `gorm:"column:discarded;type:char(1);not null;default:N"`
	CreatedAt      time.Time `gorm:"column:created_at;autoCreateTime"`
	UpdatedAt      time.Time `gorm:"column:updated_at;autoUpdateTime"`
}

func (BrainModel) TableName() string {
	return "brains"
}

// BrainRepo implements biz.BrainRepo using GORM and PostgreSQL.
type BrainRepo struct {
	db *gorm.DB
}

// NewBrainRepo builds a BrainRepo.
func NewBrainRepo(db *gorm.DB) *BrainRepo {
	return &BrainRepo{db: db}
}

func (r *BrainRepo) Create(ctx context.Context, b *biz.Brain, actor string) (*biz.Brain, error) {
	row := BrainModel{
		Name:           b.Name,
		Provider:       b.Provider,
		ModelName:      b.ModelName,
		CurlTemplate:   b.CurlTemplate,
		EndpointURL:    b.EndpointURL,
		HTTPMethod:     b.HTTPMethod,
		HeadersJSON:    b.HeadersJSON,
		AuthKeyRef:     b.AuthKeyRef,
		DefaultParams:  b.DefaultParams,
		TimeoutSeconds: b.TimeoutSeconds,
		Discarded:      biz.DiscardedNo,
	}

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			return mapBrainDBError(err)
		}
		if err := WriteAudit(tx, "brain", row.ID, "", "create", actor); err != nil {
			return mapBrainDBError(err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return brainModelToBiz(&row), nil
}

func (r *BrainRepo) Put(ctx context.Context, b *biz.Brain, actor string) (*biz.Brain, error) {
	var row BrainModel

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Single atomic UPDATE ... RETURNING avoids race with Discard and eliminates 2 extra SELECTs.
		updates := map[string]any{
			"name":            b.Name,
			"provider":        b.Provider,
			"model_name":      b.ModelName,
			"curl_template":   b.CurlTemplate,
			"endpoint_url":    b.EndpointURL,
			"http_method":     b.HTTPMethod,
			"headers_json":    b.HeadersJSON,
			"auth_key_ref":    b.AuthKeyRef,
			"default_params":  b.DefaultParams,
			"timeout_seconds": b.TimeoutSeconds,
			"updated_at":      time.Now().UTC(),
		}
		res := tx.Model(&row).
			Clauses(clause.Returning{}).
			Where("id = ? AND discarded = ?", b.ID, biz.DiscardedNo).
			Updates(updates)
		if res.Error != nil {
			return mapBrainDBError(res.Error)
		}
		if res.RowsAffected == 0 {
			return biz.ErrBrainNotFound
		}
		if err := WriteAudit(tx, "brain", row.ID, "", "put", actor); err != nil {
			return mapBrainDBError(err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return brainModelToBiz(&row), nil
}

func (r *BrainRepo) Patch(ctx context.Context, id string, updates map[string]any, actor string) (*biz.Brain, error) {
	var row BrainModel

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Copy map and add updated_at so false, 0, and "" are saved accurately.
		patch := make(map[string]any, len(updates)+1)
		for k, v := range updates {
			patch[k] = v
		}
		patch["updated_at"] = time.Now().UTC()

		res := tx.Model(&row).
			Clauses(clause.Returning{}).
			Where("id = ? AND discarded = ?", id, biz.DiscardedNo).
			Updates(patch)
		if res.Error != nil {
			return mapBrainDBError(res.Error)
		}
		if res.RowsAffected == 0 {
			return biz.ErrBrainNotFound
		}
		if err := WriteAudit(tx, "brain", row.ID, "", "patch", actor); err != nil {
			return mapBrainDBError(err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return brainModelToBiz(&row), nil
}

func (r *BrainRepo) Get(ctx context.Context, id string) (*biz.Brain, error) {
	var row BrainModel
	err := r.db.WithContext(ctx).
		Where("id = ? AND discarded = ?", id, biz.DiscardedNo).
		First(&row).Error
	if err != nil {
		return nil, mapBrainDBError(err)
	}
	return brainModelToBiz(&row), nil
}

func (r *BrainRepo) List(ctx context.Context, limit int, offset int) ([]*biz.Brain, error) {
	var rows []BrainModel
	err := r.db.WithContext(ctx).
		Where("discarded = ?", biz.DiscardedNo).
		Order("created_at DESC, id DESC").
		Limit(limit).
		Offset(offset).
		Find(&rows).Error
	if err != nil {
		return nil, mapBrainDBError(err)
	}
	out := make([]*biz.Brain, 0, len(rows))
	for i := range rows {
		out = append(out, brainModelToBiz(&rows[i]))
	}
	return out, nil
}

func (r *BrainRepo) Discard(ctx context.Context, id string, actor string) (*biz.Brain, error) {
	var row BrainModel

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND discarded = ?", id, biz.DiscardedNo).
			First(&row).Error
		if err != nil {
			return mapBrainDBError(err)
		}

		// Fix #6: Block discarding a brain still referenced by an active agent or draft.
		// Use EXISTS (stops at first matching row) instead of full COUNT(*).
		var inUse bool
		checkSQL := `SELECT EXISTS(SELECT 1 FROM agents WHERE brain_id = ? AND discarded = 'N')
			OR EXISTS(SELECT 1 FROM agent_drafts WHERE brain_id = ? AND discarded = 'N')`
		if err := tx.Raw(checkSQL, id, id).Scan(&inUse).Error; err != nil {
			return mapBrainDBError(err)
		}
		if inUse {
			return fmt.Errorf("%w: brain is used by an active agent or draft", biz.ErrBrainConflict)
		}

		now := time.Now().UTC()
		updates := map[string]any{
			"discarded":  biz.DiscardedYes,
			"updated_at": now,
		}
		if err := tx.Model(&row).Updates(updates).Error; err != nil {
			return mapBrainDBError(err)
		}
		row.Discarded = biz.DiscardedYes
		row.UpdatedAt = now
		if err := WriteAudit(tx, "brain", row.ID, "", "discard", actor); err != nil {
			return mapBrainDBError(err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return brainModelToBiz(&row), nil
}

func brainModelToBiz(row *BrainModel) *biz.Brain {
	return &biz.Brain{
		ID:             row.ID,
		Name:           row.Name,
		Provider:       row.Provider,
		ModelName:      row.ModelName,
		CurlTemplate:   row.CurlTemplate,
		EndpointURL:    row.EndpointURL,
		HTTPMethod:     row.HTTPMethod,
		HeadersJSON:    row.HeadersJSON,
		AuthKeyRef:     row.AuthKeyRef,
		DefaultParams:  row.DefaultParams,
		TimeoutSeconds: row.TimeoutSeconds,
		Discarded:      row.Discarded,
		CreatedAt:      row.CreatedAt,
		UpdatedAt:      row.UpdatedAt,
	}
}

func mapBrainDBError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return biz.ErrBrainNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgErrUniqueViolation {
		return fmt.Errorf("%w: brain name already exists", biz.ErrBrainConflict)
	}
	return err
}
