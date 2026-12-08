//go:build integration

package store_test

import (
	"errors"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
)

func TestDeviceAuthorizationAndCLIRevocation(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	now := time.Now()
	if err := s.RecoverAdministrator(ctx, "alice", "a long private password"); err != nil {
		t.Fatal(err)
	}
	browser, err := s.Login(ctx, "alice", "a long private password", now)
	if err != nil {
		t.Fatal(err)
	}
	device, err := s.CreateDevice(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExchangeDevice(ctx, device.DeviceCode, now); !errors.Is(err, access.ErrAuthorizationPending) {
		t.Fatal(err)
	}
	if err := s.ApproveDevice(ctx, device.UserCode, "missing", now); !errors.Is(err, access.ErrCredentials) {
		t.Fatal("approved without browser session", err)
	}
	if err := s.ApproveDevice(ctx, device.UserCode, browser.Session.ID, now); err != nil {
		t.Fatal(err)
	}
	login, err := s.ExchangeDevice(ctx, device.DeviceCode, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExchangeDevice(ctx, device.DeviceCode, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatal("replayed device secret", err)
	}
	caller, err := s.AuthenticateCLI(ctx, "alice", login.Session.ID, now)
	if err != nil || caller.Proof != access.ByCLIToken {
		t.Fatal(caller, err)
	}
	if _, err := s.Authenticate(ctx, login.Token, "", true, false, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatal("refresh credential accepted as cookie", err)
	}
	if _, err := s.RefreshCLI(ctx, browser.Token, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatal("cookie accepted as refresh", err)
	}
	if _, err := s.RefreshCLI(ctx, login.Token, now.Add(31*24*time.Hour)); !errors.Is(err, access.ErrCredentials) {
		t.Fatal("expired refresh accepted", err)
	}
	refreshed, err := s.RefreshCLI(ctx, login.Token, now.Add(time.Hour))
	if err != nil || refreshed.Session.ID != login.Session.ID {
		t.Fatal(err)
	}
	if err := s.RevokeSession(ctx, login.Session.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RefreshCLI(ctx, login.Token, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatal("revoked refresh accepted", err)
	}
	if _, err := s.AuthenticateCLI(ctx, "alice", login.Session.ID, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatal("revoked CLI session accepted", err)
	}
}
func TestDeviceApprovalDoesNotSurviveBrowserRevocation(t *testing.T) {
	s, _ := authStore(t)
	ctx := t.Context()
	now := time.Now()
	if err := s.RecoverAdministrator(ctx, "alice", "a long private password"); err != nil {
		t.Fatal(err)
	}
	browser, err := s.Login(ctx, "alice", "a long private password", now)
	if err != nil {
		t.Fatal(err)
	}
	device, err := s.CreateDevice(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ApproveDevice(ctx, device.UserCode, browser.Session.ID, now); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeSession(ctx, browser.Session.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExchangeDevice(ctx, device.DeviceCode, now); !errors.Is(err, access.ErrCredentials) {
		t.Fatal("revocation lost race", err)
	}
}
