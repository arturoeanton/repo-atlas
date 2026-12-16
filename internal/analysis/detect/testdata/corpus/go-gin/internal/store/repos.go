package store

import (
	"context"

	"gorm.io/gorm"
)

type User struct {
	ID    uint   `gorm:"primaryKey" json:"id"`
	Email string `gorm:"uniqueIndex" json:"email"`
	Name  string `json:"name"`
}

type Category struct {
	ID   uint   `gorm:"primaryKey" json:"id"`
	Name string `json:"name"`
}

type Product struct {
	ID         uint   `gorm:"primaryKey" json:"id"`
	Name       string `json:"name"`
	PriceCents int64  `json:"price_cents"`
	CategoryID uint   `json:"category_id"`
}

// ---- users ----

type UserRepository struct{ db *gorm.DB }

func NewUserRepository(db *gorm.DB) *UserRepository { return &UserRepository{db: db} }

func (r *UserRepository) FindAll(ctx context.Context) ([]User, error) {
	var us []User
	return us, r.db.WithContext(ctx).Order("id").Find(&us).Error
}

func (r *UserRepository) FindByID(ctx context.Context, id uint) (*User, error) {
	var u User
	return &u, r.db.WithContext(ctx).First(&u, id).Error
}

func (r *UserRepository) Create(ctx context.Context, u *User) error {
	return r.db.WithContext(ctx).Create(u).Error
}

func (r *UserRepository) Save(ctx context.Context, u *User) error {
	return r.db.WithContext(ctx).Save(u).Error
}

// ---- products ----

type ProductRepository struct{ db *gorm.DB }

func NewProductRepository(db *gorm.DB) *ProductRepository { return &ProductRepository{db: db} }

func (r *ProductRepository) FindAll(ctx context.Context, category string) ([]Product, error) {
	q := r.db.WithContext(ctx).Model(&Product{})
	if category != "" {
		q = q.Joins("JOIN categories ON categories.id = products.category_id").Where("categories.name = ?", category)
	}
	var ps []Product
	return ps, q.Find(&ps).Error
}

func (r *ProductRepository) FindByID(ctx context.Context, id uint) (*Product, error) {
	var p Product
	return &p, r.db.WithContext(ctx).First(&p, id).Error
}

func (r *ProductRepository) Create(ctx context.Context, p *Product) error {
	return r.db.WithContext(ctx).Create(p).Error
}

func (r *ProductRepository) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&Product{}, id).Error
}

// ---- categories ----

type CategoryRepository struct{ db *gorm.DB }

func NewCategoryRepository(db *gorm.DB) *CategoryRepository { return &CategoryRepository{db: db} }

func (r *CategoryRepository) FindAll(ctx context.Context) ([]Category, error) {
	var cs []Category
	return cs, r.db.WithContext(ctx).Find(&cs).Error
}

func (r *CategoryRepository) FindByID(ctx context.Context, id uint) (*Category, error) {
	var c Category
	return &c, r.db.WithContext(ctx).First(&c, id).Error
}

func (r *CategoryRepository) Create(ctx context.Context, c *Category) error {
	return r.db.WithContext(ctx).Create(c).Error
}

func (r *CategoryRepository) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&Category{}, id).Error
}
