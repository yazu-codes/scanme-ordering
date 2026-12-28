package middleware

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/yazu-codes/scanme-ordering.git/internal/service"
)

// claims are the ones scanme-auth puts in its tokens.
type claims struct {
	UserID uint   `json:"user_id"`
	Role   string `json:"role"`
	Menus  string `json:"menus"` // "1,4,7"
	jwt.RegisteredClaims
}

const userKey = "user"

// Auth lets in anybody with a valid token from scanme-auth.
func Auth(secret string) gin.HandlerFunc {
	parser := jwt.NewParser(jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired())
	return func(c *gin.Context) {
		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !ok {
			abort(c, http.StatusUnauthorized, "unauthorized", "a bearer token is required")
			return
		}
		var cl claims
		if _, err := parser.ParseWithClaims(token, &cl, func(*jwt.Token) (any, error) {
			return []byte(secret), nil
		}); err != nil {
			abort(c, http.StatusUnauthorized, "unauthorized", "invalid token")
			return
		}
		if cl.Role != "admin" && cl.Role != "user" {
			abort(c, http.StatusForbidden, "forbidden", "insufficient permissions")
			return
		}
		menuIDs, err := parseMenus(cl.Menus)
		if err != nil {
			abort(c, http.StatusForbidden, "forbidden", "invalid menu associations")
			return
		}
		c.Set(userKey, service.User{ID: cl.UserID, Admin: cl.Role == "admin", MenuIDs: menuIDs})
		c.Next()
	}
}

// AdminOnly must come after Auth.
func AdminOnly(c *gin.Context) {
	if !User(c).Admin {
		abort(c, http.StatusForbidden, "forbidden", "insufficient permissions")
		return
	}
	c.Next()
}

func User(c *gin.Context) service.User {
	user, _ := c.Get(userKey)
	u, _ := user.(service.User)
	return u
}

func parseMenus(list string) ([]int64, error) {
	ids := []int64{}
	for _, part := range strings.Split(list, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func abort(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{"code": code, "error": message})
}
