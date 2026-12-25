package entra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2/clientcredentials"
)

// graphClient calls Microsoft Graph with the app's own credentials.
type graphClient struct {
	http *http.Client
	base string
}

func (s *Service) graph(set Settings) *graphClient {
	cc := &clientcredentials.Config{
		ClientID:     set.ClientID,
		ClientSecret: set.ClientSecret,
		TokenURL:     s.authority + "/" + set.TenantID + "/oauth2/v2.0/token",
		Scopes:       []string{"https://graph.microsoft.com/.default"},
	}
	c := cc.Client(context.Background())
	c.Timeout = 30 * time.Second
	return &graphClient{http: c, base: "https://graph.microsoft.com/v1.0"}
}

type graphError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (g *graphClient) get(ctx context.Context, u string, out any, headers ...string) error {
	if !strings.HasPrefix(u, "https://") {
		u = g.base + u
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := g.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var ge graphError
		json.NewDecoder(resp.Body).Decode(&ge)
		if ge.Error.Code == "Authorization_RequestDenied" || resp.StatusCode == http.StatusForbidden {
			return fmt.Errorf("microsoft graph denied access (grant the GroupMember.Read.All and User.Read.All application permissions with admin consent): %s", ge.Error.Message)
		}
		return fmt.Errorf("microsoft graph: %s %s", resp.Status, ge.Error.Message)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type page[T any] struct {
	Value    []T    `json:"value"`
	NextLink string `json:"@odata.nextLink"`
}

func getAll[T any](ctx context.Context, g *graphClient, u string, headers ...string) ([]T, error) {
	var out []T
	for u != "" {
		var p page[T]
		if err := g.get(ctx, u, &p, headers...); err != nil {
			return nil, err
		}
		out = append(out, p.Value...)
		u = p.NextLink
	}
	return out, nil
}

// GraphUser is a user returned by Graph.
type GraphUser struct {
	ID                string `json:"id"`
	DisplayName       string `json:"displayName"`
	Mail              string `json:"mail"`
	UserPrincipalName string `json:"userPrincipalName"`
	AccountEnabled    *bool  `json:"accountEnabled"`
}

func (u GraphUser) username() string {
	if u.Mail != "" {
		return strings.ToLower(u.Mail)
	}
	return strings.ToLower(u.UserPrincipalName)
}

// GraphGroup is a group returned by Graph.
type GraphGroup struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Description string `json:"description"`
	Mail        string `json:"mail,omitempty"`
}

func (g *graphClient) memberOf(ctx context.Context, oid string) ([]string, error) {
	gs, err := getAll[GraphGroup](ctx, g, "/users/"+url.PathEscape(oid)+"/transitiveMemberOf/microsoft.graph.group?$select=id&$top=999")
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(gs))
	for i, x := range gs {
		ids[i] = x.ID
	}
	return ids, nil
}

func (g *graphClient) members(ctx context.Context, groupID string) ([]GraphUser, error) {
	return getAll[GraphUser](ctx, g, "/groups/"+url.PathEscape(groupID)+"/transitiveMembers/microsoft.graph.user?$select=id,displayName,mail,userPrincipalName,accountEnabled&$top=999")
}

// SearchGroups finds Entra ID groups by name (for mapping in the UI).
func (s *Service) SearchGroups(ctx context.Context, q string) ([]GraphGroup, error) {
	set, err := s.Load(ctx)
	if err != nil {
		return nil, err
	}
	if !set.Enabled {
		return nil, errors.New("Microsoft 365 is not configured")
	}
	u := "/groups?$select=id,displayName,description,mail&$top=25&$orderby=displayName&$count=true"
	if q = strings.TrimSpace(q); q != "" {
		q = strings.ReplaceAll(q, `"`, "")
		u += "&$search=" + url.QueryEscape(`"displayName:`+q+`"`)
	}
	var p page[GraphGroup]
	if err := s.graph(set).get(ctx, u, &p, "ConsistencyLevel", "eventual"); err != nil {
		return nil, err
	}
	if p.Value == nil {
		p.Value = []GraphGroup{}
	}
	return p.Value, nil
}

// Test checks discovery and the app credentials.
func (s *Service) Test(ctx context.Context, set Settings) error {
	if set.FileAccessCheckMinutes == 0 {
		set.FileAccessCheckMinutes = defaultCheckMinutes
	}
	if err := set.Validate(); err != nil {
		return err
	}
	if _, err := s.oidcDiscovery(ctx, set.TenantID); err != nil {
		return err
	}
	tok, err := (&clientcredentials.Config{
		ClientID: set.ClientID, ClientSecret: set.ClientSecret,
		TokenURL: s.authority + "/" + set.TenantID + "/oauth2/v2.0/token",
		Scopes:   []string{"https://graph.microsoft.com/.default"},
	}).Token(ctx)
	if err != nil {
		return fmt.Errorf("client credentials rejected: %w", err)
	}
	if !tok.Valid() {
		return errors.New("no token received")
	}
	return nil
}

func (s *Service) oidcDiscovery(ctx context.Context, tenant string) (*http.Response, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.issuer(tenant)+"/.well-known/openid-configuration", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach login.microsoftonline.com: %w", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tenant %s not found (%s)", tenant, resp.Status)
	}
	return resp, nil
}

// SyncStatus reports the last background sync.
type SyncStatus struct {
	Running    bool      `json:"running"`
	LastRun    time.Time `json:"lastRun,omitempty"`
	LastOK     bool      `json:"lastOk"`
	Error      string    `json:"error,omitempty"`
	Groups     int       `json:"groups"`
	Users      int       `json:"users"`
	Created    int       `json:"created"`
	Disabled   int       `json:"disabled"`
	DurationMs int64     `json:"durationMs"`
}

// Status returns the sync status.
func (s *Service) Status() SyncStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.sync
	st.Running = s.syncing
	return st
}

// Sync mirrors the members of every mapped Entra group into Portwell.
func (s *Service) Sync(ctx context.Context) (SyncStatus, error) {
	s.mu.Lock()
	if s.syncing {
		s.mu.Unlock()
		return s.Status(), errors.New("a sync is already running")
	}
	s.syncing = true
	s.mu.Unlock()
	start := time.Now()
	res, err := s.doSync(ctx)
	res.LastRun, res.DurationMs, res.LastOK = start.UTC(), time.Since(start).Milliseconds(), err == nil
	if err != nil {
		res.Error = err.Error()
		s.log.Warn("entra group sync failed", "err", err)
	} else {
		s.log.Info("entra group sync done", "groups", res.Groups, "users", res.Users, "created", res.Created)
	}
	s.mu.Lock()
	s.sync, s.syncing = res, false
	s.mu.Unlock()
	return res, err
}

func (s *Service) doSync(ctx context.Context) (SyncStatus, error) {
	var res SyncStatus
	set, err := s.Load(ctx)
	if err != nil {
		return res, err
	}
	if !set.Enabled || !set.GroupSync {
		return res, errors.New("group sync is not enabled")
	}
	mapped, err := s.st.MappedGroups(ctx)
	if err != nil {
		return res, err
	}
	g := s.graph(set)
	seen := map[string]bool{}
	for _, grp := range mapped {
		members, err := g.members(ctx, grp.EntraGroupID)
		if err != nil {
			return res, fmt.Errorf("group %s: %w", grp.Name, err)
		}
		res.Groups++
		var ids []string
		for _, m := range members {
			name := m.username()
			if name == "" || !domainAllowed(set.AllowedDomains, name) {
				continue
			}
			before, _ := s.st.GetUserByEntraOID(ctx, m.ID)
			u, err := s.upsertUser(ctx, set, m.ID, name, m.DisplayName, strings.ToLower(m.Mail), false)
			if err != nil {
				s.log.Warn("entra sync: skip user", "user", name, "err", err)
				continue
			}
			if before == nil {
				res.Created++
			}
			if m.AccountEnabled != nil && !*m.AccountEnabled && !u.Disabled {
				u.Disabled = true
				if err := s.st.UpdateUser(ctx, u); err == nil {
					res.Disabled++
					if s.OnUserDisabled != nil {
						s.OnUserDisabled(u.ID)
					}
				}
			}
			ids = append(ids, u.ID)
			if !seen[u.ID] {
				seen[u.ID] = true
				res.Users++
			}
		}
		if err := s.st.SetEntraGroupMembers(ctx, grp.ID, ids); err != nil {
			return res, err
		}
	}
	return res, nil
}

// Run performs the background sync on the configured interval.
func (s *Service) Run(ctx context.Context) {
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		next := 15 * time.Minute
		if set, err := s.Load(ctx); err == nil && set.Enabled && set.GroupSync && set.SyncIntervalMinutes > 0 {
			next = time.Duration(set.SyncIntervalMinutes) * time.Minute
			if last := s.Status().LastRun; last.IsZero() || time.Since(last) >= next-time.Minute {
				_, _ = s.Sync(ctx)
			}
		}
		timer.Reset(next)
	}
}
