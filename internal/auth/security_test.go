package auth

import (
	"net"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

func TestLimiterPolicy(t *testing.T) {
	l := NewLimiter()
	_, office, _ := net.ParseCIDR("192.168.0.0/16")
	var blocked []string
	l.OnBlock = func(proto, ip, user string, _ time.Time) { blocked = append(blocked, proto+"|"+ip+"|"+user) }
	l.Configure(LimiterPolicy{Enabled: true, Max: 2, Window: time.Minute, Block: time.Minute, Protocols: []string{"ftp"}, Exempt: []*net.IPNet{office}})

	l.Fail("sftp", "1.1.1.1", "a") // not protected
	l.Fail("sftp", "1.1.1.1", "a")
	if l.Blocked("sftp", "1.1.1.1", "a") || len(l.List()) != 0 {
		t.Fatal("sftp is not protected")
	}
	l.Fail("ftps", "1.1.1.1", "a") // ftps counts as ftp
	l.Fail("ftp", "1.1.1.1", "A")
	if !l.Blocked("ftp", "1.1.1.1", "a") || l.Blocked("ftp", "1.1.1.1", "b") {
		t.Fatal("user block from address")
	}
	if len(blocked) != 1 || blocked[0] != "ftp|1.1.1.1|a" {
		t.Fatalf("OnBlock: %v", blocked)
	}
	for range 6 {
		l.Fail("ftp", "1.1.1.1", "x")
	}
	if !l.Blocked("ftp", "1.1.1.1", "anyone") {
		t.Fatal("address block after 3x failures")
	}
	for range 10 {
		l.Fail("ftp", "192.168.1.10", "a")
	}
	if l.Blocked("ftp", "192.168.1.10", "a") {
		t.Fatal("exempt address blocked")
	}
	if l.Unblock("1.1.1.1", ""); l.Blocked("ftp", "1.1.1.1", "a") || len(l.List()) != 0 {
		t.Fatal("unblock")
	}
	l.Configure(LimiterPolicy{Enabled: false})
	for range 10 {
		l.Fail("ftp", "2.2.2.2", "a")
	}
	if l.Blocked("ftp", "2.2.2.2", "a") {
		t.Fatal("disabled limiter blocks")
	}
}

func TestTOTPAndRecoveryCodes(t *testing.T) {
	k, err := NewTOTP("Portwell", "eva@example.com")
	if err != nil || k.Secret == "" || k.QR == "" {
		t.Fatalf("new: %v %v", k, err)
	}
	now := time.Now()
	c, _ := totp.GenerateCodeCustom(k.Secret, now, totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	step, ok := CheckTOTP(k.Secret, c[:3]+" "+c[3:], now)
	if !ok || step != now.Unix()/30 {
		t.Fatalf("check: %d %v", step, ok)
	}
	if _, ok := CheckTOTP(k.Secret, c, now.Add(5*time.Minute)); ok {
		t.Fatal("old code accepted")
	}
	codes, hashes := NewRecoveryCodes(10)
	if len(codes) != 10 || len(codes[0]) != 11 || HashRecoveryCode(codes[0]) != hashes[0] || HashRecoveryCode(" "+codes[0]+" ") != hashes[0] {
		t.Fatalf("codes: %v", codes)
	}
	if LooksLikeTOTP(codes[0]) || !LooksLikeTOTP("123 456") {
		t.Fatal("LooksLikeTOTP")
	}
}
