package service

import (
	"testing"
)

func TestPasswordHashAndVerify(t *testing.T) {
	orig := pbkdf2Iterations
	pbkdf2Iterations = 10000
	defer func() { pbkdf2Iterations = orig }()
	h, err := hashPassword("super-secret-123")
	if err != nil {
		t.Fatalf("hashPassword failed: %v", err)
	}
	if !verifyPassword("super-secret-123", h) {
		t.Fatalf("expected valid password to verify")
	}
	if verifyPassword("wrong-password", h) {
		t.Fatalf("expected wrong password to fail verification")
	}
	h2, err := hashPassword("super-secret-123")
	if err != nil {
		t.Fatalf("second hashPassword failed: %v", err)
	}
	if h == h2 {
		t.Fatalf("expected unique random salt per hash")
	}
}
