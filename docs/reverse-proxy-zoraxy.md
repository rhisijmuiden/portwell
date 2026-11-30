# Behind Zoraxy (or another reverse proxy)

Portwell's web UI, API, sharing links and WebDAV all use one HTTP port
(8080), so a single proxy rule gives them HTTPS.

## Zoraxy

1. **HTTP Proxy > Create**: matching host `files.example.com`, target
   `http://<portwell-host>:8080`. Turn on TLS (ACME / Let's Encrypt) for the
   host.
2. Turn on **WebSocket** support (live presence uses Server-Sent Events and
   works through it) and raise the upload size limit if you set one.
3. In Portwell's config (or environment) set:

   ```yaml
   http:
     publicURL: https://files.example.com
     trustedProxies: ["192.168.1.10/32"]   # Zoraxy's address
   ```

   `publicURL` is used for invitation and sharing links, Microsoft 365
   redirects and logos in mails. `trustedProxies` makes Portwell trust
   `X-Forwarded-For` and `X-Forwarded-Proto` from Zoraxy only, so the real
   client IP appears in the activity log and brute-force protection.
4. Microsoft 365: register `https://files.example.com/api/v1/auth/entra/callback`
   as the redirect URI ([guide](microsoft-365.md)).

## FTP, FTPS and SFTP

These are not HTTP, so Zoraxy's HTTP proxy cannot carry them. Either forward
the ports on your firewall directly to the Portwell host, or use a Zoraxy
**Stream Proxy** (TCP) per port: 21, 990, 2222, and the passive range
50000-50100 for FTP.

With a stream proxy, turn on PROXY protocol in Zoraxy and list Zoraxy under
`trustedProxies`, so Portwell sees the real client address. Set **Protocols >
Passive IP address** to the public address clients connect to.

FTPS uses Portwell's own certificate (self-signed by default). Upload your
certificate under **Protocols** so clients trust it, for example the same
Let's Encrypt certificate Zoraxy uses for the host name.

## Other proxies

Nginx, Caddy, Traefik and IIS ARR work the same way: forward to port 8080,
pass `Host`, `X-Forwarded-For` and `X-Forwarded-Proto`, disable response
buffering for `/api/v1/presence/stream`, allow large request bodies, and set
`publicURL` and `trustedProxies`.
