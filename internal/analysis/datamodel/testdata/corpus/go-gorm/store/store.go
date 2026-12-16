package store

import (
	"context"

	"github.com/acme/billing/models"
	"github.com/jmoiron/sqlx"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type Store struct {
	gdb *gorm.DB
	db  *sqlx.DB
}

type AuditEntry struct {
	UserID int64  `db:"user_id"`
	Event  string `db:"event"`
}

func Open(dsn string) (*Store, error) {
	gdb, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		return nil, err
	}
	if err := gdb.AutoMigrate(&models.User{}, &models.Profile{}, &models.Language{}, &models.Order{}, &models.Invoice{}); err != nil {
		return nil, err
	}
	return &Store{gdb: gdb, db: sqlx.NewDb(nil, "pgx")}, nil
}

func (s *Store) CreateOrder(o *models.Order) error {
	return s.gdb.Create(o).Error
}

func (s *Store) ActiveEmails(ctx context.Context) ([]string, error) {
	var out []string
	err := s.db.SelectContext(ctx, &out, "SELECT email FROM users WHERE deleted_at IS NULL")
	return out, err
}

func (s *Store) Audit(ctx context.Context, e AuditEntry) error {
	_, err := s.db.NamedExecContext(ctx, "INSERT INTO audit_log (user_id, event) VALUES (:user_id, :event)", e)
	return err
}
