# OIDC Login Plugin

Adds a "Sign in with X" button to the Navidrome login page for each configured OpenID Connect provider (Keycloak,
Authentik, Authelia, Dex, Google...). It uses the [Auth capability](../../README.md#auth).

## What it does

- Reads the provider's discovery document (`{issuer}/.well-known/openid-configuration`).
- Sends the browser to the provider with the authorization code flow, PKCE (`S256`), a `nonce` and Navidrome's `state`.
- On the way back, exchanges the code at the token endpoint (`client_secret_basic` or `client_secret_post`, as the
  provider supports) and checks the ID token: its RS256 or ES256 signature against the provider's JWKS (key chosen by
  `kid`), `iss`, `aud` and `azp`, `exp` and `iat` (2 minutes of clock skew), and the `nonce`. Algorithms come from the
  discovery document, limited to RS256 and ES256, so `none` and `HS256` tokens are refused.
- Tells Navidrome who the user is: the subject is `iss|sub`, so a renamed user still logs into the same account.
- Caches the discovery document and the JWKS in the plugin's KV store for an hour. When a token names an unknown
  `kid`, it fetches the JWKS again once, so key rotation works.

## Configuration

Configure it in Navidrome under Plugins → OIDC Login. `idps` is a list; each entry becomes one button:

| Field            | Required | Default                | Description                                                                    |
|------------------|----------|------------------------|--------------------------------------------------------------------------------|
| `id`             | yes      |                        | Login ID in the redirect URI, `[a-z0-9_-]{1,32}`                               |
| `label`          | yes      |                        | Button text                                                                    |
| `issuer`         | yes      |                        | Issuer URL, exactly as the discovery document's `issuer`                       |
| `clientId`       | yes      |                        | Client ID registered at the provider                                           |
| `clientSecret`   | no       |                        | Client secret; leave empty for a public client                                 |
| `scopes`         | no       | `openid profile email` | Scopes to request                                                              |
| `usernameClaim`  | no       | `preferred_username`   | ID token claim used as the Navidrome username. The login fails if it's missing |
| `linkByUsername` | no       | `false`                | Link a first login to the existing user with the same username                 |
| `createUsers`    | no       | `false`                | Create a user on a first login                                                 |

```json
{
  "idps": [
    {
      "id": "keycloak",
      "label": "Sign in with Keycloak",
      "issuer": "https://sso.example.com/realms/home",
      "clientId": "navidrome",
      "clientSecret": "change-me",
      "createUsers": true
    }
  ]
}
```

Some providers don't send `preferred_username`: use `email` for Google, and `name` for Dex's static password users.

Turn on `linkByUsername` only when the provider's usernames are the same people as your Navidrome users: anyone who
can pick a username at the provider can take over the Navidrome account with that name.

## Provider setup

Register a confidential (or public) client with this redirect URI, where `{id}` is the `id` of the entry:

```
https://navidrome.example.com/auth/plugin/oidc-login/{id}/callback
```

Navidrome builds it from the request, or from `BaseURL` when set, including any base path. The plugin ID is the
`.ndp` file name, `oidc-login` here.

## Navidrome setup

1. Copy `oidc-login.ndp` to the plugins folder and enable the plugin.
2. Set its configuration as above.
3. Choose which users may log in with it in the plugin's **Users** permission. `createUsers` only works when the
   plugin is allowed for **all users**. Navidrome never makes a created user an admin, and refuses a login for any
   user not on the list, linked users included.

The `http` permission uses `"requiredHosts": ["*"]`, as the provider address comes from the configuration and may be
on the local network.

## Building

```bash
make -C plugins/examples oidc-login   # writes plugins/examples/oidc-login.ndp
cd plugins/examples/oidc-login && go test ./...
```
