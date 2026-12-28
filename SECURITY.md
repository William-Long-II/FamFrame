# Security Policy

FamFrame is designed to run in people's homes and hold sensitive family data (calendars, photos, login accounts, and optional location check-ins). We take security reports seriously and appreciate responsible disclosure.

## Supported Versions

Security patches are actively released for the latest minor version line:

| Version | Supported |
| ------- | --------- |
| `v1.3.x` | :white_check_mark: Yes |
| `v1.2.x` | :x: Upgrade to latest `v1.3.x` |
| `v1.0.x` – `v1.1.x` | :x: Upgrade to latest `v1.3.x` |

## Built-In Security Controls

FamFrame is built with defense-in-depth out of the box:

- **Zero-shell scratch container** running as non-root UID `10001` with zero OS packages.
- **Encrypted credentials at rest** (AES-256-GCM via `APP_ENCRYPTION_KEY`) for OAuth/OIDC client secrets and refresh tokens.
- **Argon2id / bcrypt hashed passwords & Parent PINs**, HMAC-SHA256 signed device-bound PIN unlock cookies, and `HttpOnly` + `SameSite=Lax` + `Secure` session cookies.
- **CSRF Origin & `Sec-Fetch-Site` enforcement**, hardened HTTP security headers (`X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy`, `Permissions-Policy`, HSTS), per-IP rate limiting on authentication/PIN/pairing endpoints, and outbound SSRF protection on `.ics` / OIDC URLs.
- **Invite-only SSO & WebAuthn Passkeys** — external sign-ins never auto-create accounts for uninvited emails.

## Reporting a Vulnerability

**Please do not report security vulnerabilities through public GitHub issues.**

Instead, please report them privately using GitHub's built-in **Private Vulnerability Reporting**:

1. Go to the **Security** tab of this repository: [https://github.com/William-Long-II/FamFrame/security](https://github.com/William-Long-II/FamFrame/security)
2. Click **"Report a vulnerability"** (or **"Advisories" → "New draft security advisory"**).
3. Include as much detail as possible:
   - Affected FamFrame version / commit
   - Steps to reproduce or proof-of-concept
   - Potential impact (e.g., auth bypass, XSS, SSRF, credential exposure)
   - Any suggested remediation if you have one

### What to Expect

- **Acknowledgement:** We aim to acknowledge receipt within **72 hours**.
- **Assessment & Fix:** We will investigate, confirm the severity, and work on a patch as quickly as possible.
- **Disclosure:** Once a fix is released, we will publish a release note and credit the reporter (unless you prefer to remain anonymous).

## Self-Hosting Security Best Practices

If you run FamFrame on a public domain:

- Always serve FamFrame behind **HTTPS** (e.g., Caddy, Traefik, or Nginx) and set `COOKIE_SECURE=true` and `BASE_URL=https://...`.
- Generate a unique random 32-byte hex `APP_ENCRYPTION_KEY` (`openssl rand -hex 32`) — never reuse the example key.
- Set a **Parent PIN** under **Settings → Wall Kiosks** for wall-mounted displays so kids or guests can't modify household settings.
- Keep your container updated (`docker compose pull && docker compose up -d`).
