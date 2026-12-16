package models

import "time"

type Order struct {
	ID       uint `gorm:"primaryKey"`
	UserID   uint `gorm:"not null;index"`
	User     User
	Total    int64
	Status   string `gorm:"type:varchar(20);default:'new'"`
	Notes    *string
	PaidAt   *time.Time
	internal string
	Ignored  string `gorm:"-"`
}

// Invoice uses a custom table name.
type Invoice struct {
	Number  string `gorm:"primaryKey;column:invoice_no"`
	OrderID uint
	Order   Order
}

func (Invoice) TableName() string { return "billing_invoices" }
