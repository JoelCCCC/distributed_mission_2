package middleware

import (
	"testing"

	"github.com/google/uuid"
)

func TestTokenRoundTripAndRBAC(t *testing.T) {
	secret := "test-jwt-secret"
	userID := uuid.New()
	deptA := uuid.New()
	deptB := uuid.New()

	token, err := GenerateToken(secret, userID, "alice@example.com", "USER", &deptA)
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}

	claims, err := ParseToken(secret, token)
	if err != nil {
		t.Fatalf("ParseToken failed: %v", err)
	}

	if claims.UserID != userID || claims.Role != "USER" || claims.DepartmentID == nil || *claims.DepartmentID != deptA {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	if !CanAccessDepartment(claims, deptA) {
		t.Errorf("expected user to access own department")
	}
	if CanAccessDepartment(claims, deptB) {
		t.Errorf("expected user NOT to access another department")
	}

	adminClaims := &Claims{UserID: uuid.New(), Role: "ADMIN"}
	if !CanAccessDepartment(adminClaims, deptA) || !CanAccessDepartment(adminClaims, deptB) {
		t.Errorf("expected admin to access all departments")
	}
}
