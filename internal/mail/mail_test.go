package mail

import (
	"reflect"
	"strings"
	"testing"
)

func TestLocalesMatch(t *testing.T) {
	if !reflect.DeepEqual(LocaleKeys("en"), LocaleKeys("nl")) {
		t.Fatal("en and nl mail locales have different keys")
	}
}

func TestRenderAllTemplates(t *testing.T) {
	b := Default().Branding
	b.OrgName = "Acme <Files>"
	for _, name := range Templates {
		for _, lang := range []string{"en", "nl"} {
			r, err := Render(b, "https://x.test/logo.png", name, lang, Sample(name, lang))
			if err != nil {
				t.Fatalf("%s/%s: %v", name, lang, err)
			}
			if r.Subject == "" || !strings.Contains(r.HTML, "<html") || r.Text == "" {
				t.Fatalf("%s/%s: empty output", name, lang)
			}
			if strings.Contains(r.HTML, "Acme <Files>") {
				t.Fatalf("%s/%s: organisation name not escaped", name, lang)
			}
			for _, s := range []string{r.Subject, r.Text} {
				if strings.Contains(s, "{") {
					t.Fatalf("%s/%s: unreplaced placeholder in %q", name, lang, s)
				}
			}
		}
	}
}

func TestValidate(t *testing.T) {
	s := Default()
	s.Enabled = true
	if err := s.Validate(); err == nil {
		t.Fatal("expected error without host")
	}
	s.Host, s.FromAddress, s.Username, s.Password = "smtp.example.com", "files@example.com", "u", "p"
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	s.Auth = AuthXOAUTH2
	s.OAuth2 = OAuth2{Provider: "microsoft", Flow: FlowClientCredentials, ClientID: "c", ClientSecret: "s"}
	if err := s.Validate(); err == nil {
		t.Fatal("expected tenant error")
	}
	s.OAuth2.TenantID = "t"
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if u, sc := s.OAuth2.tokenEndpoint(); !strings.Contains(u, "/t/oauth2/v2.0/token") || sc != "https://outlook.office365.com/.default" {
		t.Fatal(u, sc)
	}
}

func TestDKIM(t *testing.T) {
	priv, _, err := GenerateDKIMKey()
	if err != nil {
		t.Fatal(err)
	}
	name, val, err := DKIMRecord(DKIM{Domain: "example.com", Selector: "pw", PrivateKey: priv})
	if err != nil {
		t.Fatal(err)
	}
	if name != "pw._domainkey.example.com" || !strings.HasPrefix(val, "v=DKIM1; k=rsa; p=") {
		t.Fatal(name, val)
	}
}
