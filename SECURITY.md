# Security Policy

## Supported Versions

Security updates are applied to the latest `main` branch and the most recent minor release series.

| Version | Supported |
| --- | --- |
| `main` / latest release | Yes |
| Older releases | Best effort |

## Reporting a Vulnerability

**Please do not report security vulnerabilities through public GitHub issues.**

Instead, please use GitHub's private **Report a vulnerability** workflow under the repository's **Security** tab (`https://github.com/NeverTeaser/apex/security/advisories/new`).

Please include:
- Affected component and version/commit SHA
- Clear reproduction steps or proof-of-concept
- Potential impact (e.g. tenant boundary bypass, SSRF, secret leakage, sandbox escape, RBAC bypass)

We aim to acknowledge reports within 48 hours and coordinate a fix and disclosure timeline with you.

## Security Architecture Notes

Apex is designed around defense-in-depth for untrusted agent execution:
- **Sandbox Isolation**: Agent workloads execute inside gVisor sandboxes managed by AX / Substrate with workspace-confined file access and symlink-escape guards.
- **Zero-Plaintext Egress**: LLM, Git, and MCP credentials are injected server-side via Kubernetes Secrets and AX `atenet-egress` so sandboxes never receive raw API keys.
- **Human-in-the-Loop (HITL) Controls**: Guarded tool invocations pause before execution and require explicit `manage`-scoped approval.
- **Multi-Tenant & End-User Isolation**: Scoped API keys, RBAC checks, `X-End-User-Id` session isolation, outbound SSRF guards, and `Content-Security-Policy: sandbox` headers on inline artifact previews.
- **No Plaintext Secrets in Git**: Never commit `deploy/secrets.yaml`, `.env`, or production credentials.
