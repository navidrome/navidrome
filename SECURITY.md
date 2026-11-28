# Security Policy

## Reporting a vulnerability

Please report vulnerabilities privately, through [GitHub Security Advisories](https://github.com/navidrome/navidrome/security/advisories/new). Do not open a public issue.

Fixes go into the next release. Older versions do not get patches, so test against the latest release AND `master`.

A report we can act on has:

- The Navidrome version you tested, and any config options you changed from the defaults.
- Steps you actually ran against a real Navidrome instance, with the real requests and responses. Expected or predicted output is not a reproduction.
- What an attacker gains that they could not already do with the access the attack needs.

AI tools are fine for finding issues, but you must verify every claim yourself before reporting. Reports we cannot reproduce will be closed.

For hardening advice, see [Security Considerations](https://www.navidrome.org/docs/usage/admin/security/) in the docs.

## Before you report: known non-issues

These come up often. Each one is a deliberate trade-off, not a vulnerability. Reports about them will be closed with a link to this section.

### Default password encryption key

Claims: the default `PasswordEncryptionKey` is hardcoded, passwords are stored in a recoverable form, or secrets (passwords, the JWT signing secret) can be recovered from a copy of `navidrome.db`.

The Subsonic API authenticates with `t = md5(password + salt)`, where the client picks the salt. The server can only check that if it can recover the plaintext password, so passwords are encrypted, not hashed. bcrypt or argon2 would break every Subsonic client. The default key is [documented as obfuscation only](https://www.navidrome.org/docs/usage/admin/security/#encrypted-passwords). Set your own `PasswordEncryptionKey` to protect the passwords and the JWT secret at rest. Anyone who can read `navidrome.db` with the default key already has every password, so forging a token from it adds nothing.

### Subsonic authentication scheme

Claims: the Subsonic token, salt or password is sent in the URL; a sniffed URL can be replayed; the `u` parameter can name another user.

This is how the Subsonic API is defined, and clients depend on it. Navidrome cannot change it without breaking them. Over HTTPS the path and query string are encrypted and are not visible on the wire, so run Navidrome behind HTTPS. A token stops working when the user's password changes. Clients that support the [OpenSubsonic API key extension](https://opensubsonic.github.io/docs/extensions/apikeyauth/) can send an `apiKey` instead. A key is not derived from the password, is stored hashed, and can be revoked per player. The `u` parameter does not pick whose data a request touches: a request always acts as the user whose credentials or session authenticated it.

### First-run admin setup

Claims: `/auth/createAdmin` needs no authentication; an attacker can create the first admin before the owner does; concurrent requests can create more than one admin; with reverse-proxy authentication, the first user to log in becomes admin.

Until the first user exists, setup is open by design, the same as in Jellyfin, GitLab, Grafana and most self-hosted apps. An attacker who can reach the server during that window can already create the first admin outright, so a race adds nothing, and any extra admin shows up in the Users list. Create the admin account right after the first launch, before you expose the server to an untrusted network. The UI prompts for it immediately. Reverse-proxy authentication follows the same rule as the web UI: the first user created becomes admin.

### Reverse-proxy authentication headers

Claims: a forged `Remote-User` (or the configured `ExtAuth.UserHeader`) header logs in as any user.

The header is only honored from peers listed in `ExtAuth.TrustedSources`. Anyone who can send requests through a trusted proxy controls every login anyway. Setting `ExtAuth.TrustedSources` to a range like `0.0.0.0/0` turns the check off. See [Externalized authentication](https://www.navidrome.org/docs/usage/admin/security/#externalized-authentication).

### Dependency scanner findings

Claims: a scanner (Trivy, Grype, Dependabot, Dynatrace, and so on) lists a CVE in a Go module or in the Docker base image.

Dependabot bumps these weekly. A finding is only a Navidrome vulnerability if Navidrome calls the vulnerable code. If [`govulncheck`](https://go.dev/doc/tutorial/govulncheck) reports a reachable call path, report it with that output. Otherwise, open a regular issue or a pull request with the bump.

### Not security issues

UI errors, crashes that need no attacker, feature requests, and base image upgrades belong in [regular issues](https://github.com/navidrome/navidrome/issues).

## Duplicates and credit

- Credit goes to the first report of an issue. Later reports of the same issue are closed as duplicates.
- A report about a bug that is already fixed in a public commit or pull request is closed as a duplicate, without credit.
