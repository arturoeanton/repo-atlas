package models

import "gorm.io/gorm"

// User is an account. The password is stored as a bcrypt hash.
type User struct {
	gorm.Model
	Email        string `gorm:"uniqueIndex;not null"`
	Name         string
	PasswordHash string `gorm:"not null"`
	ManagerID    *uint
	Manager      *User
	Profile      Profile
	Orders       []Order
	Languages    []Language `gorm:"many2many:user_languages;"`
}

// Profile belongs to a user (has-one from User).
type Profile struct {
	ID            uint `gorm:"primaryKey"`
	UserID        uint `gorm:"uniqueIndex"`
	Bio           string
	Phone         string
	PhoneVerified bool
}

type Language struct {
	ID   uint   `gorm:"primaryKey"`
	Code string `gorm:"size:5;unique"`
}
