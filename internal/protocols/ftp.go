package protocols

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	ftpserver "github.com/fclairamb/ftpserverlib"

	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// ftpServer is one FTP listener (explicit FTPS on the main port, or
// implicit FTPS on its own port).
type ftpServer struct {
	deps     *Deps
	set      FTPSettings
	implicit bool
	certs    *certSource
	srv      *ftpserver.FtpServer
	ln       net.Listener

	mu      sync.Mutex
	clients map[uint32]ftpserver.ClientContext
}

func startFTP(d *Deps, set FTPSettings, certs *certSource, implicit bool) (*ftpServer, error) {
	addr := set.Listen
	if implicit {
		addr = set.ImplicitListen
	}
	ln, err := listen(addr, set.ProxyProtocol, d.TrustedProxies)
	if err != nil {
		return nil, err
	}
	if implicit {
		ln = tls.NewListener(ln, certs.tlsConfig())
	}
	f := &ftpServer{deps: d, set: set, implicit: implicit, certs: certs, ln: ln, clients: map[uint32]ftpserver.ClientContext{}}
	f.srv = ftpserver.NewFtpServer(f)
	f.srv.Logger = d.Log.With("component", f.name())
	if err := f.srv.Listen(); err != nil {
		ln.Close()
		return nil, err
	}
	go func() {
		if err := f.srv.Serve(); err != nil && !errors.Is(err, net.ErrClosed) {
			d.Log.Debug("ftp server stopped", "err", err)
		}
	}()
	return f, nil
}

func (f *ftpServer) name() string {
	if f.implicit {
		return "ftps-implicit"
	}
	return "ftp"
}

func (f *ftpServer) addr() string { return f.ln.Addr().String() }

func (f *ftpServer) stop() {
	_ = f.srv.Stop()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, cc := range f.clients {
		_ = cc.Close()
	}
}

// GetSettings implements ftpserver.MainDriver.
func (f *ftpServer) GetSettings() (*ftpserver.Settings, error) {
	s := &ftpserver.Settings{
		Listener:                 f.ln,
		ListenAddr:               f.ln.Addr().String(),
		Banner:                   f.set.Banner,
		PassiveTransferPortRange: ftpserver.PortRange{Start: f.set.PassivePortStart, End: f.set.PassivePortEnd},
		IdleTimeout:              f.set.IdleTimeout,
		ConnectionTimeout:        30,
		DisableActiveMode:        false,
		ActiveTransferPortNon20:  true,
		EnableHASH:               true,
		DisableSite:              true,
		DisableASCIIConversion:   true,
	}
	if f.set.PassiveIP != "" {
		s.PublicHost = f.set.PassiveIP
	}
	switch {
	case f.implicit:
		s.TLSRequired = ftpserver.ImplicitEncryption
	case f.set.TLS == "required":
		s.TLSRequired = ftpserver.MandatoryEncryption
	default:
		s.TLSRequired = ftpserver.ClearOrEncrypted
	}
	return s, nil
}

// GetTLSConfig implements ftpserver.MainDriver.
func (f *ftpServer) GetTLSConfig() (*tls.Config, error) {
	if f.set.TLS == "off" && !f.implicit {
		return nil, errors.New("TLS is disabled on this server")
	}
	return f.certs.tlsConfig(), nil
}

// ClientConnected implements ftpserver.MainDriver.
func (f *ftpServer) ClientConnected(cc ftpserver.ClientContext) (string, error) {
	if !f.deps.allowed(auth.ProtoFTP, cc.RemoteAddr().String()) {
		return "Access from your address is not allowed", errors.New("address not allowed")
	}
	f.mu.Lock()
	f.clients[cc.ID()] = cc
	f.mu.Unlock()
	return f.set.Banner, nil
}

// ClientDisconnected implements ftpserver.MainDriver.
func (f *ftpServer) ClientDisconnected(cc ftpserver.ClientContext) {
	f.mu.Lock()
	delete(f.clients, cc.ID())
	f.mu.Unlock()
	if s, ok := cc.Extra().(*Session); ok {
		s.Close(f.deps)
	}
}

// AuthUser implements ftpserver.MainDriver.
func (f *ftpServer) AuthUser(cc ftpserver.ClientContext, user, pass string) (ftpserver.ClientDriver, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	remote := cc.RemoteAddr().String()
	res, err := f.deps.Auth.Password(ctx, auth.ProtoFTP, user, pass, hostOnly(remote))
	if err != nil {
		return nil, err
	}
	proto := "ftp"
	if f.implicit || cc.HasTLSForControl() {
		proto = "ftps"
	}
	sess, err := OpenSession(ctx, f.deps, res.User, SessionOptions{
		Protocol: proto, RemoteAddr: remote, Client: cc.GetClientVersion(), Method: res.Method, Microsoft: res.Microsoft,
		PathFn: cc.Path, CloseFn: func() { cc.Close() },
	})
	if err != nil {
		return nil, fmt.Errorf("cannot open your shares: %w", err)
	}
	cc.SetExtra(sess)
	return &ftpDriver{UserFs: sess.Fs}, nil
}

// PostAuthMessage implements ftpserver.MainDriverExtensionPostAuthMessage.
func (f *ftpServer) PostAuthMessage(_ ftpserver.ClientContext, _ string, authErr error) string {
	if errors.Is(authErr, auth.ErrLocked) {
		return "Too many failed attempts, try again later"
	}
	if errors.Is(authErr, auth.ErrReauth) {
		return f.deps.reauthMessage()
	}
	if authErr != nil {
		return "Sign-in failed. Use your app password (create one in the Portwell web interface)."
	}
	return "Welcome to Portwell"
}

// ftpDriver adds FTP-specific extensions to the user's view.
type ftpDriver struct {
	*vfs.UserFs
}

// GetAvailableSpace implements ftpserver.ClientDriverExtensionAvailableSpace.
func (d *ftpDriver) GetAvailableSpace(dir string) (int64, error) {
	free, _, err := d.Free(dir)
	return free, err
}
