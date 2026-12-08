package auth

import "testing"

var fast = Argon2Params{Memory: 1024, Time: 1, Threads: 1}

func TestPassword(t *testing.T) {
	h, err := HashPassword("correct horse battery", fast)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyPassword("correct horse battery", h); !ok || err != nil {
		t.Fatalf("verify good: %v %v", ok, err)
	}
	if ok, _ := VerifyPassword("wrong horse battery", h); ok {
		t.Fatal("wrong password accepted")
	}
	h2, _ := HashPassword("correct horse battery", fast)
	if h == h2 {
		t.Fatal("salt not random")
	}
	if _, err := VerifyPassword("x", "$2a$10$bcrypt"); err == nil {
		t.Fatal("foreign hash accepted")
	}
}

func TestPolicy(t *testing.T) {
	if CheckPasswordPolicy("short") == nil {
		t.Fatal("short password accepted")
	}
	if err := CheckPasswordPolicy("ääääääääääää"); err != nil {
		t.Fatalf("12 runes rejected: %v", err)
	}
}

func TestRoles(t *testing.T) {
	if !Has(RoleOperator, PermContainerStop) || Has(RoleViewer, PermContainerStop) || Has(RoleOperator, PermUserManage) {
		t.Fatal("role mapping wrong")
	}
	if Has(RoleAuditor, PermContainerLogs) || !Has(RoleAuditor, PermAuditRead) {
		t.Fatal("auditor mapping wrong")
	}
	if ValidRole("root") || !ValidRole(RoleViewer) {
		t.Fatal("ValidRole wrong")
	}
}
