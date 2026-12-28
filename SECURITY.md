# Security Policy

FamFrame is designed to run in people's homes and hold sensitive family data (calendars, photos, login accounts, and optional location check-ins). We take security reports seriously and appreciate responsible disclosure.

## Supported Versions

Security patches are actively released for the latest minor version line:

| Version | Supported |
| ------- | --------- |
| `v1.2.x` | :white_check_mark: Yes |
| `v1.1.x` | :x: Upgrade to latest `v1.2.x` |
| `v1.0.x` | :x: Upgrade to latest `v1.2.x` |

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
- Generate a unique random 32-byte hex `ENCRYPTION_KEY` (`openssl rand -hex 32`) — never reuse the example key.
- Set a **Parent PIN** under **Settings → Wall Kiosks** for wall-mounted displays so kids or guests can't modify household settings.
- Keep your container updated (`docker compose pull && docker compose up -d`).
