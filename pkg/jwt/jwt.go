package jwt

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/convox/convox/pkg/structs"
	"github.com/golang-jwt/jwt/v4"
)

type TokenData struct {
	User      string
	Role      string
	Scope     string
	ExpiresAt time.Time
}

type JwtManager struct {
	signKey []byte
}

func NewJwtManager(signKey string) *JwtManager {
	return &JwtManager{
		signKey: []byte(signKey),
	}
}

func (j *JwtManager) ReadToken(duration time.Duration) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"user":      "system-read",
		"role":      structs.ConvoxRoleRead,
		"expiresAt": time.Now().UTC().Add(duration).Unix(),
	})

	// Sign and get the complete encoded token as a string using the secret
	tokenString, err := token.SignedString(j.signKey)
	if err != nil {
		return "", err
	}
	return tokenString, nil
}

func (j *JwtManager) WriteToken(duration time.Duration) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"user":      "system-write",
		"role":      structs.ConvoxRoleReadWrite,
		"expiresAt": time.Now().UTC().Add(duration).Unix(),
	})

	// Sign and get the complete encoded token as a string using the secret
	tokenString, err := token.SignedString(j.signKey)
	if err != nil {
		return "", err
	}
	return tokenString, nil
}

func (j *JwtManager) AdminToken(duration time.Duration) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"user":      "system-admin",
		"role":      structs.ConvoxRoleAdmin,
		"expiresAt": time.Now().UTC().Add(duration).Unix(),
	})

	// Sign and get the complete encoded token as a string using the secret
	tokenString, err := token.SignedString(j.signKey)
	if err != nil {
		return "", err
	}
	return tokenString, nil
}

// ScopedToken returns a write token that is valid only within scope.
func (j *JwtManager) ScopedToken(user, scope string, duration time.Duration) (string, error) {
	if scope == "" {
		return "", fmt.Errorf("scope required")
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"user":      user,
		"role":      structs.ConvoxRoleReadWrite,
		"scope":     scope,
		"expiresAt": time.Now().UTC().Add(duration).Unix(),
	})

	return token.SignedString(j.signKey)
}

func (j *JwtManager) Verify(token string) (*TokenData, error) {
	d := &TokenData{}
	tk, err := jwt.Parse(token, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}

		return j.signKey, nil
	})
	if err != nil {
		return nil, err
	}

	if !tk.Valid {
		return nil, fmt.Errorf("invalid token")
	}
	claims, ok := tk.Claims.(jwt.MapClaims)
	if !ok {
		return nil, fmt.Errorf("invalid token")
	}

	// Explicit type-assertion guards on every claim. Without these, a
	// malformed claim (string where float expected, missing claim,
	// etc.) panics the api pod. Returning a plain error preserves the
	// existing failure semantics for legitimate calls and gives
	// downstream callers a single error path to handle.
	user, ok := claims["user"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid token: user claim missing or wrong type")
	}
	role, ok := claims["role"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid token: role claim missing or wrong type")
	}
	expiresAtRaw, ok := claims["expiresAt"].(float64)
	if !ok {
		return nil, fmt.Errorf("invalid token: expiresAt claim missing or wrong type")
	}
	if raw, ok := claims["scope"]; ok {
		scope, ok := raw.(string)
		if !ok || scope == "" {
			return nil, fmt.Errorf("invalid token: scope claim empty or wrong type")
		}
		d.Scope = scope
	}
	d.User = user
	d.Role = role
	d.ExpiresAt = time.Unix(int64(expiresAtRaw), 0)
	if d.ExpiresAt.UTC().Before(time.Now().UTC()) {
		return nil, fmt.Errorf("token is expired")
	}
	return d, nil
}

// Fingerprint identifies a token in logs without revealing it; "" when token is not a JWT.
func Fingerprint(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}

	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) == 0 {
		return ""
	}

	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1] + "." + base64.RawURLEncoding.EncodeToString(sig)))

	return hex.EncodeToString(sum[:])[:12]
}
