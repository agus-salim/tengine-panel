package auth

import "testing"

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("StrongPass123!")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if !VerifyPassword(hash, "StrongPass123!") {
		t.Fatal("VerifyPassword should return true for matching password")
	}
	if VerifyPassword(hash, "WrongPass") {
		t.Fatal("VerifyPassword should return false for wrong password")
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("expected error for short password")
	}
}
