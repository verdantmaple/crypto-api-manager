package services

import (
	"crypto/rand"
	"encoding/hex"

	"errors"
	"github.com/crypto-manager/internal/crypto"
	"log/slog"
	"time"

	"github.com/crypto-manager/internal/config"
	"github.com/crypto-manager/internal/database"
	"github.com/crypto-manager/internal/models"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

type AuthService struct {
	aes *crypto.AESCrypto
}

func NewAuthService() *AuthService {
	return &AuthService{}
}

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type LoginResponse struct {
	Token       string      `json:"token"`
	User        models.User `json:"user"`
	Permissions []string    `json:"permissions"`
	ExpireAt    int64       `json:"expire_at"`
}

type RegisterRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Nickname string `json:"nickname"`
}

func (s *AuthService) Login(req LoginRequest) (*LoginResponse, error) {
	if req.Username == "" || req.Password == "" {
		return nil, errors.New("用户名和密码不能为空")
	}

	var user models.User
	result := database.GetDB().Where("username = ?", req.Username).First(&user)
	if result.Error != nil {
		return nil, errors.New("用户名或密码错误")
	}

	if !user.IsActive {
		return nil, errors.New("账号已被禁用")
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(req.Password)); err != nil {
		return nil, errors.New("用户名或密码错误")
	}

	now := time.Now()
	database.GetDB().Model(&user).Update("last_login", &now)

	return s.issueLoginResponse(user)
}

func (s *AuthService) issueLoginResponse(user models.User) (*LoginResponse, error) {

	cfg := config.Get()
	expiry := time.Duration(cfg.Security.JWTExpiryHours) * time.Hour
	expireAt := time.Now().Add(expiry)

	claims := jwt.MapClaims{
		"user_id":  user.ID,
		"username": user.Username,
		"role":     user.Role,
		"exp":      expireAt.Unix(),
		"iat":      time.Now().Unix(),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString([]byte(cfg.Security.JWTSecret))
	if err != nil {
		return nil, errors.New("生成令牌失败")
	}

	permService := NewPermissionService()
	permissions, err := permService.GetEffectivePermissions(&user)
	if err != nil {
		slog.Warn("Failed to resolve permissions, using role defaults", "user_id", user.ID, "error", err)
		if defaults, ok := models.DefaultRolePermissions[user.Role]; ok {
			permissions = defaults
		}
	}

	return &LoginResponse{
		Token:       tokenString,
		User:        user,
		Permissions: permissions,
		ExpireAt:    expireAt.Unix(),
	}, nil
}

const localUsername = "local"

func (s *AuthService) LocalLogin() (*LoginResponse, error) {
	if s.aes != nil && !s.aes.IsUnlocked() {
		return nil, errors.New("请先输入密码解锁")
	}
	var user models.User
	err := database.GetDB().Where("role = ?", models.RoleAdmin).Order("id ASC").First(&user).Error
	if err != nil {
		err = database.GetDB().Order("id ASC").First(&user).Error
	}
	if err != nil {

		randomPassword := make([]byte, 24)
		if _, rerr := rand.Read(randomPassword); rerr != nil {
			return nil, errors.New("生成内置用户失败")
		}
		hashed, herr := bcrypt.GenerateFromPassword([]byte(hex.EncodeToString(randomPassword)), bcrypt.DefaultCost)
		if herr != nil {
			return nil, errors.New("生成内置用户失败")
		}
		user = models.User{
			Username:            localUsername,
			Password:            string(hashed),
			Nickname:            "本机",
			Role:                models.RoleAdmin,
			PermissionOverrides: "{}",
			IsActive:            true,
		}
		if cerr := database.GetDB().Create(&user).Error; cerr != nil {
			return nil, errors.New("创建内置用户失败")
		}
		slog.Info("created builtin local user", "user_id", user.ID)
	}
	if !user.IsActive {
		return nil, errors.New("本机用户已被禁用")
	}
	now := time.Now()
	database.GetDB().Model(&user).Update("last_login", &now)
	return s.issueLoginResponse(user)
}

func (s *AuthService) SetCrypto(aes *crypto.AESCrypto) { s.aes = aes }

func (s *AuthService) Register(req RegisterRequest) (*models.User, error) {
	if req.Username == "" || req.Password == "" {
		return nil, errors.New("用户名和密码不能为空")
	}

	if len(req.Password) < 6 {
		return nil, errors.New("密码长度至少6位")
	}

	var count int64
	database.GetDB().Model(&models.User{}).Where("username = ?", req.Username).Count(&count)
	if count > 0 {
		return nil, errors.New("用户名已存在")
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, errors.New("密码加密失败")
	}

	nickname := req.Nickname
	if nickname == "" {
		nickname = req.Username
	}

	user := models.User{
		Username:            req.Username,
		Password:            string(hashedPassword),
		Nickname:            nickname,
		Role:                models.RoleAdmin,
		PermissionOverrides: "{}",
		IsActive:            true,
	}

	var userCount int64
	database.GetDB().Model(&models.User{}).Count(&userCount)
	if userCount > 0 {
		user.Role = models.RoleViewer
	}

	result := database.GetDB().Create(&user)
	if result.Error != nil {
		return nil, errors.New("创建用户失败")
	}

	return &user, nil
}

func (s *AuthService) ValidateToken(tokenString string) (jwt.MapClaims, error) {
	cfg := config.Get()

	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("无效的签名方法")
		}
		return []byte(cfg.Security.JWTSecret), nil
	})

	if err != nil {
		return nil, errors.New("无效的令牌")
	}

	if claims, ok := token.Claims.(jwt.MapClaims); ok && token.Valid {
		return claims, nil
	}

	return nil, errors.New("无效的令牌")
}

func (s *AuthService) ChangePassword(userID uint, oldPassword, newPassword string) error {
	var user models.User
	result := database.GetDB().First(&user, userID)
	if result.Error != nil {
		return errors.New("用户不存在")
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(oldPassword)); err != nil {
		return errors.New("旧密码错误")
	}

	if len(newPassword) < 6 {
		return errors.New("新密码长度至少6位")
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return errors.New("密码加密失败")
	}

	database.GetDB().Model(&user).Update("password", string(hashedPassword))
	return nil
}

func (s *AuthService) GetUserCount() int64 {
	var count int64
	database.GetDB().Model(&models.User{}).Count(&count)
	return count
}

func (s *AuthService) HasAdminUser() bool {
	var count int64
	database.GetDB().Model(&models.User{}).Where("role = ?", "admin").Count(&count)
	return count > 0
}
