package security

import "testing"

func TestGuardRules(t *testing.T) {
	s := Defaults()
	s.Rules = []Rule{
		{CIDR: "10.0.0.0/8", Action: "allow", Protocols: []string{ProtoSFTP}},
		{CIDR: "10.9.9.9", Action: "deny"},
		{CIDR: "2001:db8::/32", Action: "deny", Protocols: []string{ProtoWeb}},
	}
	s.AllowlistOnly = []string{ProtoSFTP}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	g := NewGuard(s)
	cases := []struct {
		proto, ip string
		want      bool
	}{
		{"sftp", "10.1.1.1", true},
		{"scp", "10.1.1.1", true},       // scp is sftp
		{"sftp", "192.168.1.1", false},  // allowlist only
		{"sftp", "10.9.9.9", false},     // deny wins
		{"ftp", "192.168.1.1", true},    // not restricted
		{"ftps", "10.9.9.9", false},     // deny on every protocol
		{"web", "2001:db8::1", false},   // IPv6 network
		{"webdav", "2001:db8::1", true}, // rule is web only
		{"sftp", "not-an-ip", false},
	}
	for _, c := range cases {
		if got := g.Allowed(c.proto, c.ip); got != c.want {
			t.Errorf("%s %s: got %v, want %v", c.proto, c.ip, got, c.want)
		}
	}
	var nilGuard *Guard
	if !nilGuard.Allowed("web", "1.2.3.4") {
		t.Fatal("nil guard must allow")
	}
}

func TestValidate(t *testing.T) {
	bad := []func(*Settings){
		func(s *Settings) { s.Rules = []Rule{{CIDR: "x", Action: "allow"}} },
		func(s *Settings) { s.Rules = []Rule{{CIDR: "1.2.3.4", Action: "maybe"}} },
		func(s *Settings) { s.Rules = []Rule{{CIDR: "1.2.3.4", Action: "allow", Protocols: []string{"gopher"}}} },
		func(s *Settings) { s.AllowlistOnly = []string{"web"} },
		func(s *Settings) { s.BruteForce.MaxAttempts = 1 },
		func(s *Settings) { s.BruteForce.Exempt = []string{"bad"} },
		func(s *Settings) { s.TwoFactor.Policy = "sometimes" },
	}
	for i, f := range bad {
		s := Defaults()
		f(&s)
		if err := s.Validate(); err == nil {
			t.Errorf("case %d: expected an error", i)
		}
	}
	s := Defaults()
	if s.MFARequired(false) || s.MFARequired(true) {
		t.Fatal("optional policy requires nothing")
	}
	s.TwoFactor.Policy = MFAAdmins
	if s.MFARequired(false) || !s.MFARequired(true) {
		t.Fatal("admins policy")
	}
}
