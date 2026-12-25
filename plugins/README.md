# Navidrome Plugin System

Navidrome supports WebAssembly (Wasm) plugins for extending functionality. Plugins run in a secure sandbox and can provide metadata agents, scrobblers, lyrics providers, audio similarity, and other integrations through host services like scheduling, caching, task queues, WebSockets, and Subsonic API access.

The plugin system is built on **[Extism](https://extism.org/)**, a cross-language framework for building WebAssembly plugins. You can write plugins in any language that Extism supports (Go, Rust, Python, TypeScript, and more) using their Plugin Development Kits (PDKs).

**Essential Extism Resources:**
- [Extism Documentation](https://extism.org/docs/overview) – Core concepts and architecture
- [Plugin Development Kits (PDKs)](https://extism.org/docs/concepts/pdk) – Language-specific libraries for writing plugins
- [Go PDK](https://github.com/extism/go-pdk) – Recommended for Go plugins with TinyGo
- [Rust PDK](https://github.com/extism/rust-pdk) – For Rust plugins
- [Python PDK](https://github.com/extism/python-pdk) – Experimental Python support
- [JavaScript PDK](https://github.com/extism/js-pdk) – For TypeScript/JavaScript plugins

## Table of Contents

- [Quick Start](#quick-start)
- [Plugin Basics](#plugin-basics)
- [Capabilities](#capabilities)
  - [MetadataAgent](#metadataagent)
  - [Scrobbler](#scrobbler)
  - [Lyrics](#lyrics)
  - [SonicSimilarity](#sonicsimilarity)
  - [TaskWorker](#taskworker)
  - [Lifecycle](#lifecycle)
  - [SchedulerCallback](#schedulercallback)
  - [WebSocketCallback](#websocketcallback)
  - [Auth](#auth)
- [Host Services](#host-services)
  - [HTTP](#http)
  - [Scheduler](#scheduler)
  - [Cache](#cache)
  - [KVStore](#kvstore)
  - [SQLite](#sqlite)
  - [Storage](#storage)
  - [Streams](#streams)
  - [Task](#task)
  - [WebSocket](#websocket)
  - [Library](#library)
  - [Matcher](#matcher)
  - [Artwork](#artwork)
  - [SubsonicAPI](#subsonicapi)
  - [Config](#config)
  - [Users](#users)
  - [ScrobbleRetriever](#scrobbleretriever)
- [Configuration](#configuration)
- [Command Line Interface](#command-line-interface)
- [Building Plugins](#building-plugins)
- [Examples](#examples)
- [Security](#security)

---

## Quick Start

### 1. Create a minimal plugin

Create `main.go`:

```go
package main

import "github.com/extism/go-pdk"

func main() {}

// Implement your capability functions here
```

Create `manifest.json`:

```json
{
    "name": "My Plugin",
    "author": "Your Name",
    "version": "1.0.0"
}
```

### 2. Build with TinyGo and package as .ndp

```bash
# Compile to WebAssembly
tinygo build -o plugin.wasm -target wasip1 -buildmode=c-shared .

# Package as .ndp (zip archive)
zip -j my-plugin.ndp manifest.json plugin.wasm
```

### 3. Install

Copy `my-plugin.ndp` to your Navidrome plugins folder and enable plugins in your config:

```toml
[Plugins]
Enabled = true
Folder = "/path/to/plugins"
```

---

## Plugin Basics

### What is a Plugin?

A Navidrome plugin is an `.ndp` package file (zip archive) containing:

1. **`manifest.json`** – Plugin metadata (name, author, version, permissions)
2. **`plugin.wasm`** – Compiled WebAssembly module with capability functions

### Plugin Naming

Plugins are identified by their **filename** (without `.ndp` extension), not the manifest `name` field:

- `my-plugin.ndp` → plugin ID is `my-plugin`
- The manifest `name` is the display name shown in the UI

This allows users to have multiple instances of the same plugin with different configs by renaming the files.

### The Manifest

Every plugin must include a `manifest.json` file. Example:

```json
{
  "name": "My Plugin",
  "author": "Author Name",
  "version": "1.0.0",
  "description": "What this plugin does",
  "website": "https://example.com",
  "config": {
    "schema": { ... },
    "uiSchema": { ... }
  },
  "permissions": {
    "http": {
      "reason": "Fetch metadata from external API",
      "requiredHosts": ["api.example.com", "*.musicbrainz.org"]
    }
  }
}
```

**Required fields:** `name`, `author`, `version`

**Optional fields:** `description`, `website`, `config`, `permissions`

#### Config Definition

The `config` field defines the plugin's configuration schema using [JSON Schema (draft-07)](https://json-schema.org/) and an optional [JSONForms](https://jsonforms.io/) UI schema for rendering in the Navidrome web UI:

```json
{
  "config": {
    "schema": {
      "type": "object",
      "properties": {
        "api_key": { "type": "string", "title": "API Key" },
        "max_retries": { "type": "integer", "default": 3 }
      },
      "required": ["api_key"]
    },
    "uiSchema": {
      "api_key": { "ui:widget": "password" }
    }
  }
}
```

---

## Capabilities

Capabilities define what your plugin can do. They're automatically detected based on which functions you export. A plugin can implement multiple capabilities.

### MetadataAgent

Provides artist and album metadata. All methods are **optional** — implement only the ones your data source supports.

> **Returning "not found".** When you have no data for an item, return an empty response and no
> error. In the Go PDK that is `return nil, nil`. Navidrome reads it as a definitive "not found"
> and stops asking.
>
> Return an error only when the plugin itself failed, such as an unreachable API or a broken host
> call. Navidrome retries failed calls with backoff. A plugin that errors on "no data" makes
> Navidrome retry every item it has no data for.

| Function                          | Input                      | Output                           | Description              |
|-----------------------------------|----------------------------|----------------------------------|--------------------------|
| `nd_get_artist_mbid`              | `{id, name}`               | `{mbid}`                         | Get MusicBrainz ID       |
| `nd_get_artist_url`               | `{id, name, mbid?}`        | `{url}`                          | Get artist URL           |
| `nd_get_artist_biography`         | `{id, name, mbid?}`        | `{biography}`                    | Get artist biography     |
| `nd_get_similar_artists`          | `{id, name, mbid?, limit}` | `{artists: [{name, mbid?}]}`     | Get similar artists      |
| `nd_get_artist_images`            | `{id, name, mbid?}`        | `{images: [{url, size}]}`        | Get artist images        |
| `nd_get_artist_top_songs`         | `{id, name, mbid?, count}` | `{songs: [{name, mbid?}]}`       | Get top songs            |
| `nd_get_album_info`               | `{name, artist, mbid?}`    | `{name, mbid, description, url}` | Get album info           |
| `nd_get_album_images`             | `{name, artist, mbid?}`    | `{images: [{url, size}]}`        | Get album images         |
| `nd_get_similar_songs_by_track`   | `{id, name, artist, ...}`  | `{songs: [{name, artist}]}`      | Similar songs by track   |
| `nd_get_similar_songs_by_album`   | `{id, name, artist, ...}`  | `{songs: [{name, artist}]}`      | Similar songs by album   |
| `nd_get_similar_songs_by_artist`  | `{id, name, mbid?, count}` | `{songs: [{name, artist}]}`      | Similar songs by artist  |

Similar-songs requests also carry optional `username` field. It is set only when the plugin has the [`users`](#users) permission and has been granted access to that user, otherwise it is empty. Declaring `users` means an administrator must select users (or enable "Allow all users") before the plugin can be enabled.

To use the plugin as a metadata agent, add it to your config:

```toml
Agents = "lastfm,spotify,my-plugin"
```

**Example (using Go PDK package):**

```go
package main

import "github.com/navidrome/navidrome/plugins/pdk/go/metadata"

type myPlugin struct{}

func (p *myPlugin) GetArtistBiography(input metadata.ArtistRequest) (*metadata.ArtistBiographyResponse, error) {
    return &metadata.ArtistBiographyResponse{Biography: "Biography text..."}, nil
}

func init() { metadata.Register(&myPlugin{}) }
func main() {}
```

**Example (raw wasmexport):**

```go
//go:wasmexport nd_get_artist_biography
func ndGetArtistBiography() int32 {
    var input ArtistInput
    if err := pdk.InputJSON(&input); err != nil {
        pdk.SetError(err)
        return 1
    }
    pdk.OutputJSON(BiographyOutput{Biography: "Artist biography..."})
    return 0
}
```

### Scrobbler

Integrates with external scrobbling services. All four methods are **required**.

| Function                        | Input        | Output | Description                  |
|---------------------------------|--------------|--------|------------------------------|
| `nd_scrobbler_is_authorized`    | `{username}` | `bool` | Check if user is authorized  |
| `nd_scrobbler_now_playing`      | See below    | (none) | Send now playing             |
| `nd_scrobbler_scrobble`         | See below    | (none) | Submit a scrobble            |
| `nd_scrobbler_playback_report`  | See below    | (none) | Send playback state report   |

> **Important:** Scrobbler plugins require the `users` permission in their manifest. Scrobble events are only sent for users assigned to the plugin through Navidrome's configuration.

**Manifest permission:**

```json
{
  "permissions": {
    "users": {
      "reason": "Receive scrobble events for users assigned to this plugin"
    }
  }
}
```

**NowPlaying/Scrobble Input:**

```json
{
  "username": "john",
  "track": {
    "id": "track-id",
    "title": "Song Title",
    "album": "Album Name",
    "artist": "Artist Name",
    "albumArtist": "Album Artist",
    "duration": 180.5,
    "trackNumber": 1,
    "discNumber": 1,
    "mbzRecordingId": "...",
    "mbzAlbumId": "...",
    "mbzArtistId": "..."
  },
  "timestamp": 1703270400
}
```

**PlaybackReport Input:**

Same `username` and `track` fields, plus playback state details:

```json
{
  "username": "john",
  "track": { ... },
  "state": "playing",
  "positionMs": 45000,
  "playbackRate": 1.0,
  "playerId": "player-id",
  "playerName": "My Client",
  "timestamp": 1703270400
}
```

`state` is one of `starting`, `playing`, `paused`, `stopped`, or `expired`.

**Error Handling:**

On success, return `0`. On failure, use `pdk.SetError()` with one of these error types:

- `scrobbler(not_authorized)` – User needs to re-authorize
- `scrobbler(retry_later)` – Temporary failure, Navidrome will retry
- `scrobbler(unrecoverable)` – Permanent failure, scrobble discarded

```go
import "github.com/navidrome/navidrome/plugins/pdk/go/scrobbler"

return scrobbler.ScrobblerErrorNotAuthorized
return scrobbler.ScrobblerErrorRetryLater
return scrobbler.ScrobblerErrorUnrecoverable
```

### Lyrics

Provides lyrics for tracks. The single method is **required**.

| Function                | Input                         | Output                             | Description     |
|-------------------------|-------------------------------|------------------------------------|-----------------|
| `nd_lyrics_get_lyrics`  | `{artistName, title, ...}`    | `{lyrics: [{lang, text}]}`         | Get lyrics      |

Each returned lyric entry has a `lang` (language code) and `text` field. Multiple entries can be returned for different languages.

### SonicSimilarity

Audio-similarity discovery based on acoustic features (e.g., embeddings). Both methods are **required**.

| Function                        | Input                            | Output                                     | Description                           |
|---------------------------------|----------------------------------|--------------------------------------------|---------------------------------------|
| `nd_get_sonic_similar_tracks`   | `{song, count}`                  | `{matches: [{song, similarity}]}`          | Find acoustically similar tracks      |
| `nd_find_sonic_path`            | `{startSong, endSong, count}`    | `{matches: [{song, similarity}]}`          | Find a path between two songs         |

Each match contains a `song` reference and a `similarity` score (float64, 0.0–1.0).

### TaskWorker

Processes tasks from a queue. **Required** if your plugin uses the [Task](#task) host service: declaring the `taskqueue` permission without exporting this function fails the plugin load.

| Function            | Input                                       | Output  | Description          |
|---------------------|---------------------------------------------|---------|----------------------|
| `nd_task_execute`   | `{queueName, taskID, payload, attempt}`     | `string`| Execute a queued task|

The `payload` is raw bytes (the same bytes passed to `TaskEnqueue`). The `attempt` counter starts at 1 and increments on retries. Return a string result on success.

### Lifecycle

Optional initialization callback. Called once after the plugin fully loads.

| Function     | Input | Output     | Description                    |
|--------------|-------|------------|--------------------------------|
| `nd_on_init` | `{}`  | `{error?}` | Called once after plugin loads |

Useful for initializing connections, scheduling recurring tasks, etc. Errors are logged but don't prevent the plugin from loading.

### SchedulerCallback

Receives scheduled task events. **Required** if your plugin uses the [Scheduler](#scheduler) host service: declaring the `scheduler` permission without exporting this function fails the plugin load.

| Function                  | Input                                        | Output | Description                 |
|---------------------------|----------------------------------------------|--------|-----------------------------|
| `nd_scheduler_callback`   | `{scheduleId, payload, isRecurring}`         | (none) | Handle scheduled task event |

### WebSocketCallback

Receives WebSocket events. Export any subset of these to handle events from the [WebSocket](#websocket) host service.

| Function                         | Input                           | Description                      |
|----------------------------------|---------------------------------|----------------------------------|
| `nd_websocket_on_text_message`   | `{connectionId, message}`       | Text message received            |
| `nd_websocket_on_binary_message` | `{connectionId, data}`          | Binary message received (base64) |
| `nd_websocket_on_error`          | `{connectionId, error}`         | Connection error                 |
| `nd_websocket_on_close`          | `{connectionId, code, reason}`  | Connection closed                |

Each callback invocation is subject to a 30-second timeout.

### Auth

Lets a plugin log users in through an external identity provider. Navidrome owns the routes, the login state, the user
accounts and the session. The plugin talks to the identity provider and says who the user is.

The functions below cover one kind of login, the browser redirect: a "Sign in with X" button sends the browser to the
identity provider, which sends it back with a `GET`. OpenID Connect and OAuth2 work this way. A redirect login needs all
three functions. Logins without a redirect, such as checking a password against LDAP or PAM, are not supported yet. They
may come later as new functions of this capability.

For a complete plugin, see [oidc-plugin](https://github.com/navidrome/oidc-plugin).

| Function             | Input                                 | Output                             | Description            |
|----------------------|---------------------------------------|------------------------------------|------------------------|
| `nd_auth_get_logins` | (none)                                | `{logins: [{id, label}]}`          | List the login buttons |
| `nd_auth_start`      | `{loginId, callbackUrl, state}`       | `{redirectUrl, keep}`              | Begin a login          |
| `nd_auth_callback`   | `{loginId, callbackUrl, query, keep}` | `{subject, username, name, email}` | Finish a login         |

**Manifest permissions:** the capability requires both `auth` and `users`.

```json
{
  "permissions": {
    "auth": { "reason": "Log users in with Google" },
    "users": { "reason": "Log in the users assigned to this plugin" }
  }
}
```

**How a redirect login runs:**

1. The login page shows one button per entry of `nd_auth_get_logins`. A login `id` must match `[a-z0-9_-]{1,32}`.
   Navidrome calls this function each time the login page loads, so a config change shows at once.
2. The button opens `/auth/plugin/{plugin}/{login}/login`, on the `BaseURL` host when one is set. Navidrome makes a
   random `state` and calls `nd_auth_start` with it and the absolute `callbackUrl`. The plugin returns the provider URL
   in `redirectUrl`, with both values in it (OpenID Connect and OAuth2 call them `state` and `redirect_uri`). Only `http`
   and `https` URLs are accepted.
3. Each call runs in a fresh plugin instance, so anything the callback needs (for OpenID Connect, the nonce and the PKCE
   verifier) goes in `keep`. Navidrome stores it for 10 minutes and gives it back to `nd_auth_callback`.
4. The identity provider sends the browser to `/auth/plugin/{plugin}/{login}/callback`. Navidrome checks the `state`,
   then calls `nd_auth_callback` with the query parameters (first value of each). The plugin verifies the provider's
   response (for OpenID Connect, it exchanges the code and checks the ID token), and returns the user's `subject` and
   `username`.

**The state:** it proves that the login coming back is the one this browser started, so nobody can make a browser finish
someone else's login. Navidrome checks it, not the plugin, so that no plugin can forget to. It must come back in the
callback query as `state`. For a provider without such a parameter, the plugin can add `?state=...` to the callback URL
it sends, if the provider keeps the query of that URL.

**The subject:** a permanent identifier of the user at the identity provider, at most 1024 bytes. Navidrome links it
to a user and finds that user by it on every later login, even when the username changes. For OpenID Connect, build it
from the `iss` and `sub` claims. For other providers, put the provider's URL in front of its user ID. The links stay when
the plugin is removed or a login moves to another provider, so a bare ID like `42` could match another person's account.

**Finding the user:**

1. The subject is already linked: that user. The username is ignored.
2. Not linked, the admin turned on **Link existing users**, and a user with that username exists: link to that user.
3. Not linked, the admin turned on **Create new users**, and the username is free: create a user, using `name` and
   `email`.
4. Otherwise the login is refused.

Both settings are on the plugin's page, off by default, and apply to every login of the plugin. The plugin can't read or
change them (`navidrome plugin edit` sets them with `--link-by-username` and `--create-users`). Turn on **Link existing
users** only when the usernames of every identity provider in the plugin can be trusted to be the same person.

Navidrome also enforces these limits: a user it creates is never an admin; it only creates users when the plugin is
allowed for all users, and after the first-time setup created the admin; and every user, linked ones included, must be
allowed to use the plugin.

**Never creating users:** set `AutoCreateUsers = false` in the Navidrome config to stop every plugin login, and
`ExtAuth`, from creating users. Existing users are not affected.

Errors from the plugin are logged. The browser only sees a generic message, never the plugin's error text.

**Hiding the password form:** set `HidePasswordLogin = true` in the Navidrome config to show only the plugin buttons on
the login page. The form stays when there are no buttons to show, and `/app/#/login?password` always shows it. This only
changes the page: the server still accepts passwords, as Subsonic clients need them.

---

## Host Services

Host services let your plugin call back into Navidrome for advanced functionality. Each service (except [Config](#config)) requires declaring the corresponding permission in your manifest.

### Go PDK Setup

All host service examples below use the generated Go SDK. Add this to your `go.mod`:

```
require github.com/navidrome/navidrome/plugins/pdk/go v0.0.0
replace github.com/navidrome/navidrome/plugins/pdk/go => ../../pdk/go
```

Then import:

```go
import "github.com/navidrome/navidrome/plugins/pdk/go/host"
```

### HTTP

Make HTTP requests to external services, with timeouts, redirect control, and protection against reaching private network addresses. This is the only supported way to make HTTP requests: Extism's built-in HTTP is disabled (`pdk.NewHTTPRequest` in Go, `http::request` in Rust, `extism.Http.request` in Python, `Http.request` in JS).

**Manifest permission:**

```json
{
  "permissions": {
    "http": {
      "reason": "Fetch metadata from external API",
      "requiredHosts": ["api.example.com", "*.musicbrainz.org"]
    }
  }
}
```

**Private addresses:** the check runs on the resolved IP when connecting. A named host entry (`api.example.com`, `*.example.com`) never authorizes an address that is not publicly routable on its own (loopback, private, link-local, CGNAT such as Tailscale's `100.64.0.0/10`, and other special-purpose ranges), even if its DNS points there. To reach a service on the local network, also list its IP or a CIDR (`192.168.1.10`, `10.0.0.0/8`), or use `"*"` when the user configures the address. Without `requiredHosts`, only public addresses are allowed.

**Allowed hosts:** an administrator can limit an installed plugin to a list of hosts, on the plugin's page or with `navidrome plugin edit`. The list applies to [HTTP](#http) (redirects included) and [WebSocket](#websocket), and it only narrows the manifest: a host must pass both `requiredHosts` and the list. Anything else fails with `host "x" is not in the plugin's allowed hosts`. An empty list blocks all network access. Entries are hostnames, `*.example.com`, IP addresses or CIDR ranges, without a scheme or port. They are compared with the host in the URL, not with the IP address it resolves to.

**Host functions:**

| Function       | Parameters                                                                     | Returns                                                   |
|----------------|--------------------------------------------------------------------------------|-----------------------------------------------------------|
| `http_send`    | `method, url, headers, body, timeoutMs, noFollowRedirects`                     | `statusCode, headers, body`                               |
| `http_execute` | same, with multi-value `headers` and `body` as a [stream](#streams) (optional) | `statusCode, headers` (multi-value), `body` (as a stream) |

**Limits:** Requests time out after 10 seconds by default (override per request with `timeoutMs`). Redirects are followed up to 5 times, re-checking the allowed hosts on every hop. Response bodies are capped at 10MB.

**Streaming:** `http_execute` makes the same checks as `http_send`, but its bodies are [streams](#streams), so large downloads and uploads keep memory flat:

- The response body has no size cap. `timeoutMs` covers only the wait for the response headers, including sending the request body; reading the body has no time limit of its own.
- Closing the response body ends the request. If the plugin does not close or return it, it is closed when the call ends.
- The request body is handed over: the plugin cannot use its handle again, and Navidrome closes it, also when the request fails or is cancelled. Pass a `Content-Length` header if the server needs one; otherwise the body is sent chunked.
- A request with a body does not follow `307`/`308` redirects, since the body cannot be sent twice. The plugin gets the redirect response. A body declared with `Content-Length: 0` counts as no body.
- Headers map to a list of values, as in Go's `http.Header`, so repeated headers such as `Set-Cookie` keep every value. `http_send` keeps only the first.

**Go `net/http`:** Go plugins, and SDKs they use, can make requests with `http.Client` through `http_execute`, with the `nethttp` transport in the Go PDK. See [Using `net/http`](pdk/go/README.md#using-nethttp).

**Usage:**

```go
resp, err := host.HTTPSend(host.HTTPRequest{
    Method:  "GET",
    URL:     "https://api.example.com/data",
    Headers: map[string]string{"Authorization": "Bearer " + apiKey},
})
if resp.StatusCode == 200 {
    // Process resp.Body
}
```

Download a large file to [storage](#storage) without loading it into plugin memory:

```go
resp, err := host.HTTPExecute(host.HTTPStreamRequest{Method: "GET", URL: episodeURL})
if err != nil {
    return err
}
defer resp.Body.Close()
file, err := host.StorageCreate("episodes/42.mp3")
if err != nil {
    return err
}
if _, err := stream.Copy(file.(*stream.Stream), resp.Body.(*stream.Stream)); err != nil {
    file.Close()
    return err
}
return file.Close()
```

### Scheduler

Schedule one-time or recurring tasks. Your plugin must export the [`nd_scheduler_callback`](#schedulercallback) function to receive events.

**Manifest permission:**

```json
{
  "permissions": {
    "scheduler": {
      "reason": "Schedule periodic metadata refresh"
    }
  }
}
```

**Host functions:**

| Function                      | Parameters                               | Description                 |
|-------------------------------|------------------------------------------|-----------------------------|
| `scheduler_scheduleonetime`   | `delaySeconds, payload, scheduleId?`     | Schedule one-time callback  |
| `scheduler_schedulerecurring` | `cronExpression, payload, scheduleId?`   | Schedule recurring callback |
| `scheduler_cancelschedule`    | `scheduleId`                             | Cancel a scheduled task     |

**Usage:**

```go
// Schedule one-time task in 60 seconds
scheduleID, err := host.SchedulerScheduleOneTime(60, "my-payload", "")

// Schedule recurring task with cron expression (every hour)
scheduleID, err := host.SchedulerScheduleRecurring("0 * * * *", "hourly-task", "")

// Cancel a task
err := host.SchedulerCancelSchedule(scheduleID)
```

### Cache

In-memory TTL-based cache. Each plugin has its own isolated namespace. Cleared on server restart.

**Manifest permission:**

```json
{
  "permissions": {
    "cache": {
      "reason": "Cache API responses to reduce external requests"
    }
  }
}
```

**Host functions:**

| Function          | Parameters                | Description           |
|-------------------|---------------------------|-----------------------|
| `cache_setstring` | `key, value, ttl_seconds` | Store a string        |
| `cache_getstring` | `key`                     | Get a string          |
| `cache_setint`    | `key, value, ttl_seconds` | Store an integer      |
| `cache_getint`    | `key`                     | Get an integer        |
| `cache_setfloat`  | `key, value, ttl_seconds` | Store a float         |
| `cache_getfloat`  | `key`                     | Get a float           |
| `cache_setbytes`  | `key, value, ttl_seconds` | Store bytes           |
| `cache_getbytes`  | `key`                     | Get bytes             |
| `cache_has`       | `key`                     | Check if key exists   |
| `cache_remove`    | `key`                     | Delete a cached value |

**TTL:** Pass `0` for the default (24 hours), or specify seconds.

**Usage:**

```go
// Cache a value for 1 hour
host.CacheSetString("api-response", responseData, 3600)

// Retrieve (returns value, exists, error)
value, exists, err := host.CacheGetString("api-response")
if exists {
    // Use value
}
```

### KVStore

Persistent key-value storage backed by SQLite. Survives server restarts. Each plugin has its own isolated database at `${DataFolder}/plugins/${pluginID}/kvstore.db`.

**Manifest permission:**

```json
{
  "permissions": {
    "kvstore": {
      "reason": "Store OAuth tokens and plugin state",
      "maxSize": "1MB"
    }
  }
}
```

- `maxSize`: Maximum storage size (e.g., `"1MB"`, `"500KB"`), counting the bytes of both keys and values. Default: 1MB

**Key constraints:** Maximum 256 bytes, must be valid UTF-8.

**Host functions:**

| Function                    | Parameters               | Description                       |
|-----------------------------|--------------------------|-----------------------------------|
| `kvstore_set`               | `key, value`             | Store a byte value                |
| `kvstore_setwithttl`        | `key, value, ttlSeconds` | Store with auto-expiration        |
| `kvstore_get`               | `key`                    | Retrieve a byte value             |
| `kvstore_getmany`           | `keys`                   | Retrieve multiple values at once  |
| `kvstore_has`               | `key`                    | Check if key exists               |
| `kvstore_list`              | `prefix`                 | List keys matching prefix         |
| `kvstore_delete`            | `key`                    | Delete a value                    |
| `kvstore_deletebyprefix`    | `prefix`                 | Delete all keys matching prefix   |
| `kvstore_getstorageused`    | –                        | Get current storage usage (bytes) |

**Usage:**

```go
// Store a value (as raw bytes)
token := []byte(`{"access_token": "xyz", "refresh_token": "abc"}`)
host.KVStoreSet("oauth:spotify", token)

// Store with TTL (auto-expires after 1 hour)
host.KVStoreSetWithTTL("session:abc", sessionData, 3600)

// Retrieve a value
value, exists, err := host.KVStoreGet("oauth:spotify")
if exists {
    var tokenData map[string]string
    json.Unmarshal(value, &tokenData)
}

// Batch retrieve
results, err := host.KVStoreGetMany([]string{"key1", "key2", "key3"})

// List and delete by prefix
keys, err := host.KVStoreList("user:")
host.KVStoreDeleteByPrefix("user:")

// Check storage usage
usage, err := host.KVStoreGetStorageUsed()
fmt.Printf("Using %d bytes\n", usage)
```

### SQLite

A private SQLite database for each plugin, for data that needs tables, indexes or queries. Survives server restarts. The database is at `${DataFolder}/plugins/${pluginID}/sqlite.db`, and all instances of a plugin share it.

**Manifest permission:**

```json
{
  "permissions": {
    "sqlite": {
      "reason": "Keep a local index of listening history",
      "maxSize": "10MB",
      "migrations": [
        "CREATE TABLE plays (id INTEGER PRIMARY KEY, track_id TEXT NOT NULL, played_at INTEGER NOT NULL)",
        "CREATE INDEX plays_track ON plays (track_id)"
      ],
      "options": {
        "foreignKeys": true
      }
    }
  }
}
```

- `maxSize`: Maximum database size (e.g., `"10MB"`, `"1GB"`). Default: 1MiB
- `migrations`: The database schema, as a list of SQL scripts (see below)
- `options`: Settings applied to every connection to the database:
  - `foreignKeys`: Enforce foreign key constraints. Default: `true`
  - `recursiveTriggers`: Let a trigger fire itself again, directly or through other triggers. Default: `false`

**Admin limit:** an administrator can set the size of an installed plugin's database, lower or higher than the manifest's `maxSize`, on the plugin's page or with `navidrome plugin edit --sqlite-max-size`. A limit below the database's current size keeps the data and blocks growth.

When the database reaches its size, writes fail with `database or disk is full`. Reads and deletes still work, and space freed by deletes is reused.

The size also bounds the WAL, the file next to the database where SQLite keeps recent writes. An open `QueryRows` cursor, or a long query, stops SQLite from emptying the WAL. Writes made meanwhile fail with `database or disk is full` once the WAL reaches the size, and work again when the cursor closes or the query ends. To write while reading a large result, batch the writes, or read to the end and close the cursor first.

SQLite also writes temporary files for large sorts and some queries, for example an `ORDER BY` over many rows. These files are not counted in the size and are deleted when the statement ends, so a plugin can use more disk than its size for as long as one plugin call lasts. Enable this permission only for plugins you trust.

**Value limits:** a value, and a whole stored row, can hold at most 256KB, and a table or a result at most 64 columns. A statement that would build a larger value fails with `string or blob too big`, and one with more columns with `too many columns`. Keep larger data in the plugin's [storage](#storage) folder.

**Sandbox:** the plugin only reaches its own database. `ATTACH`, `VACUUM`, temporary tables, views and triggers, and `load_extension` are refused. Of the PRAGMAs, only these are allowed:

- Read only: `foreign_keys`, `page_count`, `page_size`, `freelist_count` and `max_page_count`. The space in use is `(page_count - freelist_count) * page_size`, and the size limit is `max_page_count * page_size`.
- With or without an argument: `optimize`, `quick_check`, `integrity_check`, `foreign_key_check` and `wal_checkpoint`.
- `user_version`: read only if the manifest has `migrations`. Without them, the plugin may also set it, to keep the version of migrations it runs itself (for example in `OnInit`).

To read the schema, query `sqlite_schema`.

**Host functions:**

| Function         | Parameters    | Returns                        | Description                                          |
|------------------|---------------|--------------------------------|------------------------------------------------------|
| `sqlite_exec`    | `query, args` | `rowsAffected, lastInsertId`   | Run one or more statements that return no rows       |
| `sqlite_query`   | `query, args` | `columns, rows`                | Run one statement and return all its rows, up to 500 rows or 2MB of data (larger results fail) |
| `sqlite_queryrows` | `query, args` | `columns, rows` (a [stream](#streams)) | Run one statement and read a result of any size, row by row |

**Values:** arguments and `Query` results travel as JSON. An argument that is a whole number binds as an INTEGER, any other number as a REAL, and strings, booleans and `null` as they are. Arrays and objects are refused. In results, each row holds one value per column, in the order of `columns`: INTEGER and REAL are numbers, TEXT is a string, NULL is `null`, and a BLOB is a base64 string. JSON numbers are exact only up to 2^53, so keep larger integers in TEXT columns. A column declared as `DATE`, `DATETIME` or `TIMESTAMP` comes back as an RFC 3339 time, and one declared as `BOOLEAN` as `true` or `false`; declare the column as `TEXT` or `INTEGER` to get the stored value.

**Transactions:** a transaction must begin and end in the same `Exec` call, for example `BEGIN; ...; COMMIT`. A transaction left open at the end of a call, also after an error, is rolled back, and the call fails. Start a transaction that reads and then writes with `BEGIN IMMEDIATE`: with a plain `BEGIN`, a concurrent write can make it fail with `database is locked`.

**Migrations:** Navidrome applies the manifest's `migrations` when it loads the plugin, before any plugin code runs. Entry *i* is the script for schema version *i+1*, and may hold several statements. The version is kept in `PRAGMA user_version`. Only the entries after the current version run, all in one transaction: if one fails, none is applied and the plugin fails to load, with the error shown on its page. An entry must not begin, commit or roll back a transaction; one that does fails. The migrations must finish within 1 minute. Foreign keys are off while the migrations run, so a migration can rebuild a table that other tables refer to. If foreign keys are on, the migrations fail when they leave a row that refers to a missing row. The list is append-only: to change the schema in a new release, add an entry at the end, and never edit, remove or reorder an entry already released.

A plugin can run its own migrations instead, with `Exec`, and keep their version in `PRAGMA user_version`. Use one way or the other: with manifest `migrations`, the plugin cannot set `user_version`. Its own migrations run with foreign keys on, so rebuilding a table that other tables refer to needs manifest migrations.

**Reading large results:** `QueryRows` returns the rows as a stream that the PDK decodes one row at a time, so a result of any size reads in flat memory. Each open cursor holds a database connection until it is closed, and a plugin may keep at most 2 open, across all its running calls: a third `QueryRows` fails at once. Close a cursor as soon as you are done with it; Navidrome closes any cursor still open when the plugin call ends. A cursor gives the same values as `Query`, with integers exact over the whole int64 range.

**Usage:**

```go
_, lastID, err := host.SQLiteExec(`INSERT INTO plays (track_id, played_at) VALUES (?, ?)`, []any{"tr-1", time.Now().Unix()})

columns, rows, err := host.SQLiteQuery(`SELECT track_id, count(*) FROM plays GROUP BY track_id`, nil)
for _, row := range rows {
    trackID, count := row[0].(string), int64(row[1].(float64))
    fmt.Println(trackID, count)
}

// SQLiteOpenRows wraps SQLiteQueryRows, which returns the raw stream
cursor, err := host.SQLiteOpenRows(`SELECT track_id, played_at FROM plays ORDER BY played_at`, nil)
if err != nil {
    return err
}
defer cursor.Close()
for cursor.Next() {
    var trackID string
    var playedAt int64
    if err := cursor.Scan(&trackID, &playedAt); err != nil {
        return err
    }
    fmt.Println(trackID, playedAt)
}
if err := cursor.Err(); err != nil {
    return err
}
```

`Scan` takes `*int64`, `*int`, `*float64`, `*string`, `*[]byte`, `*bool` or `*any`, and only `*any` accepts NULL. `Values()` returns the row as `int64`, `float64`, `string`, `[]byte`, `bool` or `nil`.

In Rust, `nd_pdk::host::sqlite::open_rows` returns a `Rows` that iterates over `Result<Vec<Value>, Error>`, with `enum Value { Null, Integer(i64), Real(f64), Text(String), Blob(Vec<u8>), Bool(bool) }`. Dropping it closes the cursor:

```rust
use nd_pdk::host::sqlite::{self, Value};

let rows = sqlite::open_rows("SELECT track_id, played_at FROM plays", vec![])?;
for row in rows {
    if let [Value::Text(track_id), Value::Integer(played_at)] = row?.as_slice() {
        println!("{track_id} {played_at}");
    }
}
```

**QueryRows wire format** (for other languages): `sqlite_queryrows` returns JSON `{"columns": [...], "rows": <stream handle>}`. The stream holds the rows one after another, each with one value per column, with no row or column count; it ends only between rows. Each value is a type byte followed by its payload, little-endian:

| Type | Value   | Payload                               |
|------|---------|---------------------------------------|
| `0`  | NULL    | none                                  |
| `1`  | INTEGER | int64, 8 bytes                        |
| `2`  | REAL    | float64 (IEEE 754 bits), 8 bytes      |
| `3`  | TEXT    | uint32 byte length, then UTF-8 bytes  |
| `4`  | BLOB    | uint32 byte length, then the bytes    |
| `5`  | BOOLEAN | 1 byte, `0` or `1`                    |

A column declared as `DATE`, `DATETIME` or `TIMESTAMP` comes as TEXT in RFC 3339 form, as `Query` returns it, and one declared as `BOOLEAN` as type `5`.

### Storage

A private read-write directory, mounted into the sandbox at `/storage` and backed by `${DataFolder}/plugins/${pluginID}/storage`. Survives server restarts. Use it for data that doesn't fit a key-value store: caches, downloaded files, generated indexes.

**Manifest permission:**

```json
{
  "permissions": {
    "storage": {
      "reason": "Cache generated playlists between restarts"
    }
  }
}
```

**Host functions:**

| Function                 | Parameters | Description                                                     |
|--------------------------|------------|-----------------------------------------------------------------|
| `storage_getstoragepath` | –          | Get the guest path of the mount                                 |
| `storage_open`           | `path`     | Open a file for reading, as a [stream](#streams)                |
| `storage_create`         | `path`     | Create or truncate a file for writing, as a [stream](#streams)  |

**Usage:**

Normal WASI filesystem calls work inside the mount, so use the `os` package directly:

```go
import (
	"os"
	"path/filepath"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
)

// The path never changes, so read it once instead of per operation
var storageDir = host.StorageGetStoragePath() // "/storage"

err := os.WriteFile(filepath.Join(storageDir, "cache.json"), data, 0600)
content, err := os.ReadFile(filepath.Join(storageDir, "cache.json"))
entries, err := os.ReadDir(storageDir)
```

> **Security:** Plugins cannot create symlinks inside the mount, and `..` or absolute paths are rejected. Symlinks that already exist in the directory are still followed, so anything linked in from elsewhere remains reachable.

`StorageOpen` and `StorageCreate` give the file as a stream instead, to pass to another host function (for example as an `HTTPExecute` body) or to return to Navidrome. Their path is relative to the storage folder (`"episodes/42.mp3"`, not `"/storage/episodes/42.mp3"`) and must stay inside it; unlike the mount, they also refuse symlinks that lead outside it. `StorageCreate` creates missing parent folders, and its stream is write-only.

> **Note:** There is no size limit, unlike [KVStore](#kvstore). The directory is not deleted when a plugin is uninstalled.

### Streams

Some host functions return a **stream**: a handle to bytes that stay in Navidrome, like a file or an HTTP body. Plugins read and write streams in small pieces, so memory stays flat even for very large or endless data. No permission is needed; a plugin only gets a stream from a service it already has permission for.

**Rules:**

- A stream belongs to the plugin call that received it. When the call ends, Navidrome closes every stream the plugin did not close or return.
- A plugin can have at most 64 open streams at a time, across all its running calls.
- A stream handle from one call does not work in another call.

**Host functions and streams:**

- A host function can return a stream (`io.ReadCloser`/`io.WriteCloser` in Go, `Option<Stream>` in Rust). It belongs to the current call like any other stream. It can be `nil` in Go or `None` in Rust when there is no stream.
- Passing a stream *to* a host function hands it over: Navidrome closes it when done, and the plugin can no longer use it.
- Only streams that came from Navidrome can be passed. A reader the plugin made itself (for example `io.NopCloser(strings.NewReader(...))`) is rejected. To pass bytes the plugin has, write them to a buffer stream.

**Buffer streams:** a plugin can create a stream held in Navidrome's memory, for example to send a JSON body with `http_execute`. Writes append to it and reads consume it; reading past the end returns end of stream until more is written. It counts toward the 64 open streams and is closed with the call like any other stream. It has no size limit of its own, so write only what you would hold in plugin memory. A buffer cannot be copied into itself with `stream_copy`.

**Go:**

```go
import "github.com/navidrome/navidrome/plugins/pdk/go/stream"

s := stream.New(handle) // implements io.ReadCloser and io.WriteCloser
data, err := io.ReadAll(s)
n, err := stream.Copy(dst, src) // bytes never enter plugin memory

buf, err := stream.NewBuffer() // a buffer stream, to pass to a host function
_, err = buf.Write(payload)
resp, err := host.HTTPExecute(host.HTTPStreamRequest{Method: "POST", URL: url, Body: buf})
```

Use one `Stream` per handle; `Close` frees its buffer.

**Rust:**

```rust
use nd_pdk::types::stream::{self, Stream};
use std::io::{Read, Write};

let mut s = Stream::from_handle(handle); // std::io::Read + Write
let mut data = Vec::new();
s.read_to_end(&mut data)?;
let n = stream::copy(&dst, &src)?; // bytes never enter plugin memory

let mut buf = Stream::new_buffer()?; // a buffer stream, to pass to a host function
buf.write_all(&payload)?;
```

**Raw functions** (for Python, JavaScript, and other languages). Namespace `extism:host/user`; all params and results are `i64`. `buf` is an Extism memory block the plugin allocated; `len` must be between 1 and the block length.

| Function | Params | Result |
|---|---|---|
| `stream_read` | handle, buf, len | bytes placed at the start of `buf`; `0` = end of stream; `-1` = error |
| `stream_write` | handle, buf, len | bytes written; `-1` = error; less than `len` = error, see `stream_error` |
| `stream_copy` | dst, src | bytes copied; then call `stream_error` to check for an error |
| `stream_close` | handle | `0` = OK; `-1` = error |
| `stream_buffer` | (none) | handle of a new, empty [buffer stream](#streams), readable and writable; `-1` = error |
| `stream_error` | (none) | pointer to the error message of the most recent stream call (free it after reading); `0` = that call succeeded; `-1` = it failed, but no message could be allocated |

Call `stream_error` right after the call you are checking.

`stream_read` returns at most 1 MiB per call.

### Task

Background task queue with retry support. Plugins enqueue tasks and process them by exporting the [`nd_task_execute`](#taskworker) capability function.

**Manifest permission:**

```json
{
  "permissions": {
    "taskqueue": {
      "reason": "Process audio analysis in the background",
      "maxConcurrency": 2,
      "maxTaskDuration": 1800
    }
  }
}
```

Each plugin call is limited to 30 seconds. A task execution (`nd_task_execute`) can run up to `maxTaskDuration` seconds (default 30), capped by the server option `Plugins.MaxTaskDuration`.

**Host functions:**

| Function            | Parameters                                                    | Description                |
|---------------------|---------------------------------------------------------------|----------------------------|
| `task_createqueue`  | `name, concurrency, maxRetries, backoffMs, delayMs, retentionMs` | Create a named task queue  |
| `task_enqueue`      | `queueName, payload`                                          | Add a task to the queue    |
| `task_get`          | `taskID`                                                      | Get task status and result |
| `task_cancel`       | `taskID`                                                      | Cancel a pending task      |
| `task_clearqueue`   | `queueName`                                                   | Remove all tasks from queue|

Tasks are persisted to SQLite, so pending tasks survive server restarts. Queue behavior:

- `concurrency` – Parallel workers (default 1), capped by the manifest's `maxConcurrency`
- `maxRetries` – Retries for a failed task (default 0); `backoffMs` (default 1000) doubles on each retry
- `delayMs` – Minimum delay between consecutive task starts, useful for rate limiting (default 0)
- `retentionMs` – How long finished tasks are kept (default 1 hour, min 1 minute, max 1 week)
- Payloads are capped at 1MB

**Usage:**

```go
// Create a queue with retry configuration
host.TaskCreateQueue("analysis", host.QueueConfig{
    Concurrency: 2,
    MaxRetries:  3,
    BackoffMs:   1000,
})

// Enqueue a task
taskID, err := host.TaskEnqueue("analysis", []byte(`{"trackId": "abc"}`))

// Check task status
info, err := host.TaskGet(taskID)
fmt.Printf("Status: %s, Attempt: %d\n", info.Status, info.Attempt)
```

### WebSocket

Establish persistent WebSocket connections to external services. Your plugin must export [WebSocketCallback](#websocketcallback) functions to receive events.

**Manifest permission:**

```json
{
  "permissions": {
    "websocket": {
      "reason": "Real-time connection to service",
      "requiredHosts": ["gateway.example.com", "*.discord.gg"]
    }
  }
}
```

`requiredHosts` is mandatory here: leave it out and every connection is blocked. Unlike HTTP, there is no fallback to public addresses. Entries follow the same [private address rules](#http).

**Host functions:**

| Function                   | Parameters                      | Description       |
|----------------------------|---------------------------------|-------------------|
| `websocket_connect`        | `url, headers?, connectionId?`  | Open a connection |
| `websocket_sendtext`       | `connectionId, message`         | Send text message |
| `websocket_sendbinary`     | `connectionId, data`            | Send binary data  |
| `websocket_closeconnection`| `connectionId, code?, reason?`  | Close connection  |

**Usage:**

```go
connID, err := host.WebSocketConnect("wss://gateway.example.com", nil, "")
host.WebSocketSendText(connID, `{"op": 1, "d": null}`)
host.WebSocketCloseConnection(connID, 1000, "done")
```

### Library

Access music library metadata and optionally read files from library directories.

**Manifest permission:**

```json
{
  "permissions": {
    "library": {
      "reason": "Access library metadata for analysis",
      "filesystem": false
    }
  }
}
```

- `filesystem` – Set to `true` to enable access to library directories, read-only unless an administrator grants write access (default: `false`)

**Host functions:**

| Function                   | Parameters | Returns                   |
|----------------------------|------------|---------------------------|
| `library_getlibrary`       | `id`       | Library metadata          |
| `library_getalllibraries`  | (none)     | Array of library metadata |

**Library metadata:**

```json
{
  "id": 1,
  "name": "My Music",
  "path": "/music/collection",
  "mountPoint": "/libraries/1",
  "lastScanAt": 1703270400,
  "totalSongs": 5000,
  "totalAlbums": 500,
  "totalArtists": 200,
  "totalSize": 50000000000,
  "totalDuration": 1500000.5
}
```

> **Note:** The `path` and `mountPoint` fields are only included when `filesystem: true` is set in the permission.

**Filesystem access:**

When `filesystem: true`, your plugin can read files from library directories via WASI filesystem APIs. Each library is mounted at `/libraries/<id>`:

```go
import "os"

content, err := os.ReadFile("/libraries/1/Artist/Album/track.mp3")
entries, err := os.ReadDir("/libraries/1/Artist")
```

> **Security:** Plugins cannot create symlinks inside the mount, and `..` or absolute paths are rejected. Symlinks already present in the library are still followed, so folders linked in from elsewhere work as expected. Access is read-only unless an administrator grants the plugin write access (`navidrome plugin edit <name> --write-access`).

**Usage:**

```go
// Get a specific library
library, err := host.LibraryGetLibrary(1)
fmt.Printf("Library: %s (%d songs)\n", library.Name, library.TotalSongs)

// Get all libraries
libraries, err := host.LibraryGetAllLibraries()
for _, lib := range libraries {
    fmt.Printf("Library: %s (%d songs)\n", lib.Name, lib.TotalSongs)
}
```

### Matcher

Match externally-obtained songs (e.g. results from a recommendation or similarity API) to tracks in the local library, reusing Navidrome's matching algorithm (ID > MBID > ISRC > fuzzy title).

**Manifest permission:**

```json
{
  "permissions": {
    "matcher": {
      "reason": "Resolve external recommendations to library tracks"
    },
    "library": {
      "reason": "Required by the matcher permission"
    }
  }
}
```

> **Important:** The `matcher` permission requires the `library` permission.

**Host functions:**

| Function             | Parameters    | Returns                 |
|----------------------|---------------|-------------------------|
| `matcher_matchsongs` | `songs, opts` | Array of matched tracks |

The result has one entry per input song, in the same order; the entry for a song with no match is empty. Results are limited to the libraries the plugin (and the scoped user, if any) can access. Set `opts.username` to run the match as a specific user: their favorites and ratings inform tiebreaking, and the returned tracks carry their annotations. User scoping additionally requires the [`users`](#users) permission, with users assigned to the plugin.

**Usage:**

```go
import "github.com/navidrome/navidrome/plugins/pdk/go/types"

matches, err := host.MatcherMatchSongs([]types.SongRef{
    {Name: "Song Title", Artists: []types.ArtistRef{{Name: "Artist Name"}}},
}, host.MatchOptions{})
```

### Artwork

Generate public URLs for Navidrome artwork (albums, artists, tracks, playlists).

**Manifest permission:**

```json
{
  "permissions": {
    "artwork": {
      "reason": "Get artwork URLs for display"
    }
  }
}
```

**Host functions:**

| Function                 | Parameters | Returns     |
|--------------------------|------------|-------------|
| `artwork_getartisturl`   | `id, size` | Artwork URL |
| `artwork_getalbumurl`    | `id, size` | Artwork URL |
| `artwork_gettrackurl`    | `id, size` | Artwork URL |
| `artwork_getplaylisturl` | `id, size` | Artwork URL |

**Usage:**

```go
url, err := host.ArtworkGetAlbumUrl("album-id", 300)
```

### SubsonicAPI

Call Navidrome's Subsonic API internally (no network round-trip).

**Manifest permission:**

```json
{
  "permissions": {
    "subsonicapi": {
      "reason": "Access library data"
    },
    "users": {
      "reason": "Access user information for SubsonicAPI authorization"
    }
  }
}
```

> **Important:** The `subsonicapi` permission requires the `users` permission. Which users the plugin can act as is controlled through the Navidrome UI.

**Host functions:**

| Function              | Parameters | Returns                        |
|-----------------------|------------|--------------------------------|
| `subsonicapi_call`    | `uri`      | JSON response string           |
| `subsonicapi_callraw` | `uri`      | Content type + binary response |

**Usage:**

```go
// JSON response
response, err := host.SubsonicAPICall("getAlbumList2?type=random&size=10&u=username")

// Binary response (e.g., cover art, streams)
contentType, data, err := host.SubsonicAPICallRaw("getCoverArt?id=al-123&u=username")
```

### Config

Access plugin configuration values. Unlike `pdk.GetConfig()` which only retrieves individual values, this service can list all available configuration keys — useful for discovering dynamic configuration.

> **Note:** This service is always available and does not require a manifest permission.

**Host functions:**

| Function        | Parameters | Returns                     |
|-----------------|------------|-----------------------------|
| `config_get`    | `key`      | `value, exists`             |
| `config_getint` | `key`      | `value, exists`             |
| `config_keys`   | `prefix`   | Array of matching key names |

**Usage:**

```go
// Get a configuration value
value, exists := host.ConfigGet("api_key")

// Get an integer configuration value
count, exists := host.ConfigGetInt("max_retries")

// List all keys with a prefix (useful for user-specific config)
keys := host.ConfigKeys("user:")

// List all configuration keys
allKeys := host.ConfigKeys("")
```

### Users

Access user information for the users that the plugin has been granted access to.

**Manifest permission:**

```json
{
  "permissions": {
    "users": {
      "reason": "Display user information in status updates"
    }
  }
}
```

**Important:** Before enabling a plugin that requires the `users` permission, an administrator must configure which users the plugin can access:

1. **Allow all users** – Enable the "Allow all users" toggle in the plugin settings
2. **Select specific users** – Choose individual users from the user list

If neither option is configured, the plugin cannot be enabled.

**Host functions:**

| Function         | Parameters | Returns               |
|------------------|------------|-----------------------|
| `users_getusers` | –          | Array of User objects |
| `users_getadmins`| –          | Array of admin Users  |

**User object fields:**

| Field      | Type    | Description                    |
|------------|---------|--------------------------------|
| `userName` | string  | The user's unique username     |
| `name`     | string  | The user's display name        |
| `isAdmin`  | boolean | Whether the user is an admin   |

> **Security:** Sensitive fields like passwords, email addresses, and internal IDs are never exposed to plugins.

**Usage:**

```go
users, err := host.UsersGetUsers()
for _, user := range users {
    pdk.Log(pdk.LogInfo, "User: " + user.UserName + " (" + user.Name + ")")
}

admins, err := host.UsersGetAdmins()
```

### ScrobbleRetriever

Retrieve the scrobble history of users the plugin has been granted access to. Each scrobble carries only the media file ID and the submission time; use the Matcher host service to resolve them to track metadata.

**Manifest permission:**

```json
{
  "permissions": {
    "scrobbleRetriever": {
      "reason": "Sync scrobble history to an external service"
    },
    "users": {
      "reason": "Access user information for scrobble retrieval"
    }
  }
}
```

> **Important:** The `scrobbleRetriever` permission requires the `users` permission. Which users the plugin can act as is controlled through the Navidrome UI.

**Host functions:**

| Function                              | Parameters            | Returns                          |
|---------------------------------------|-----------------------|----------------------------------|
| `scrobbleretriever_getfirsttimestamp` | `username`            | Unix timestamp of oldest scrobble, or null |
| `scrobbleretriever_getlasttimestamp`  | `username`            | Unix timestamp of newest scrobble, or null |
| `scrobbleretriever_getscrobbles`      | `username`, `options` | One page of scrobbles + options for the next page |
| `scrobbleretriever_getscrobblecount`  | `username`, `options` | Number of scrobbles in the range |

**ScrobbleOptions fields** (all optional):

| Field           | Type    | Description                                              |
|-----------------|---------|----------------------------------------------------------|
| `fromTimestamp` | int64   | Start of the range (inclusive). Default: first scrobble  |
| `toTimestamp`   | int64   | End of the range (inclusive). Default: last scrobble     |
| `descending`    | boolean | Newest first. Default: oldest first                      |
| `maxItems`      | int     | Page size, capped at 5000 (the default)                  |
| `offset`        | int     | Managed by the host for pagination. Never set it manually |

**ScrobbleRef fields:**

| Field            | Type   | Description                                    |
|------------------|--------|------------------------------------------------|
| `id`             | int64  | Scrobble ID, unique even for duplicate submissions |
| `mediaFileId`    | string | The media file that was scrobbled              |
| `submissionTime` | int64  | Unix timestamp of the submission               |

**Usage:**

`GetScrobbles` returns one page plus the options to fetch the following page. Pass them back unchanged and repeat until they are nil:

```go
opts := host.ScrobbleOptions{MaxItems: 500}
var all []host.ScrobbleRef
for {
    page, next, err := host.ScrobbleRetrieverGetScrobbles("username", opts)
    if err != nil {
        return err
    }
    all = append(all, page...)
    if next == nil {
        break // no more scrobbles
    }
    opts = *next
}

// Range boundaries and counts
first, err := host.ScrobbleRetrieverGetFirstTimestamp("username") // nil if no scrobbles
count, err := host.ScrobbleRetrieverGetScrobbleCount("username", host.ScrobbleCountOptions{
    FromTimestamp: first,
})
```

> **Note:** The returned `next` options carry an adjusted `fromTimestamp`/`toTimestamp`, so keep a copy of your original options if you still need the range.

---

## Configuration

### Server Configuration

Enable plugins in `navidrome.toml`:

```toml
[Plugins]
Enabled = true
Folder = "/path/to/plugins"   # Default: DataFolder/plugins
AutoReload = true             # Auto-reload on file changes (dev mode)
LogLevel = "debug"            # Plugin-specific log level
CacheSize = "200MB"           # Compilation cache size limit
MaxTaskDuration = "1h"        # Upper limit for a plugin task's maxTaskDuration
```

### Plugin Configuration

Plugin configuration is managed through the Navidrome web UI. Navigate to the Plugins page, select a plugin, and edit its configuration as key-value pairs.

Access configuration values in your plugin:

```go
apiKey, ok := pdk.GetConfig("api_key")
if !ok {
    pdk.SetErrorString("api_key configuration is required")
    return 1
}
```

For more advanced access (listing keys, integer values), use the [Config](#config) host service.

---

## Command Line Interface

Manage plugins from the command line with `navidrome plugin`:

| Command                                                | Description                                                |
|--------------------------------------------------------|------------------------------------------------------------|
| `navidrome plugin list [-f table\|csv\|json]`          | List installed plugins                                     |
| `navidrome plugin info <id\|file.ndp> [-f text\|json]` | Show details for an installed plugin or a `.ndp` package   |
| `navidrome plugin validate <id\|file.ndp>`             | Validate an installed plugin or a `.ndp` package manifest  |
| `navidrome plugin enable <id>`                         | Enable a plugin                                            |
| `navidrome plugin disable <id>`                        | Disable a plugin                                           |
| `navidrome plugin edit <id>`                           | Update a plugin's config and/or permissions                |
| `navidrome plugin rescan`                              | Re-discover plugins in the plugins folder                  |

`enable`, `disable`, `edit` and `rescan` only update the database. If the server is already running, restart it to apply the changes.

**`plugin edit` flags:**

- `--config <json>` / `--config-file <path>` – Set the plugin configuration (`-` reads from stdin)
- `--users <list>` / `--all-users` – Usernames the plugin may access (comma-separated or JSON array), or all users
- `--libraries <list>` / `--all-libraries` – Library IDs the plugin may access (comma-separated or JSON array), or all libraries
- `--write-access` / `--no-write-access` – Allow or deny the plugin write access to libraries
- `--allowed-hosts <list>` – Limit the plugin to these hosts (comma-separated or JSON array; an empty list blocks all network access)
- `--restrict-hosts` – Turn the limit on or off (`=false`), keeping the stored list
- `--sqlite-max-size <size>` – Set the size of the plugin's [SQLite](#sqlite) database, instead of the size its manifest asks for (`10MB`, `2GB`; empty goes back to the manifest size)
- `--link-by-username` / `--create-users` – What the logins of an [Auth](#auth) plugin may do to the users (`=false` turns it off)

---

## Building Plugins

### Supported Languages

Plugins can be written in any language that Extism supports. We recommend:

- **Go** – Best overall experience with [TinyGo](https://tinygo.org/) and the [Go PDK](https://github.com/extism/go-pdk). Familiar syntax, excellent stdlib support.
- **Rust** – Best for performance-critical plugins. Smallest binaries, excellent type safety. Uses the [Rust PDK](https://github.com/extism/rust-pdk).
- **Python** – Best for rapid prototyping. Experimental support via [extism-py](https://github.com/extism/python-pdk). Note some limitations compared to compiled languages.
- **TypeScript** – Experimental support via [extism-js](https://github.com/extism/js-pdk).

### Go with TinyGo (Recommended)

```bash
# Install TinyGo: https://tinygo.org/getting-started/install/

# Build WebAssembly module
tinygo build -o plugin.wasm -target wasip1 -buildmode=c-shared .

# Package as .ndp
zip -j my-plugin.ndp manifest.json plugin.wasm
```

#### Using Go PDK Packages

Navidrome provides type-safe Go packages for each capability and host service in `plugins/pdk/go/`. Instead of manually exporting functions with `//go:wasmexport`, use the `Register()` pattern:

```go
package main

import "github.com/navidrome/navidrome/plugins/pdk/go/metadata"

type myPlugin struct{}

func (p *myPlugin) GetArtistBiography(input metadata.ArtistRequest) (*metadata.ArtistBiographyResponse, error) {
    return &metadata.ArtistBiographyResponse{Biography: "Biography text..."}, nil
}

func init() { metadata.Register(&myPlugin{}) }
func main() {}
```

Add to your `go.mod`:

```
require github.com/navidrome/navidrome v0.0.0
replace github.com/navidrome/navidrome => ../../..
```

**Available capability packages:**

| Package           | Import Path                          | Description                          |
|-------------------|--------------------------------------|--------------------------------------|
| `metadata`        | `plugins/pdk/go/metadata`            | Artist/album metadata providers      |
| `scrobbler`       | `plugins/pdk/go/scrobbler`           | Scrobbling services                  |
| `lyrics`          | `plugins/pdk/go/lyrics`              | Lyrics providers                     |
| `sonicsimilarity` | `plugins/pdk/go/sonicsimilarity`     | Audio similarity discovery           |
| `taskworker`      | `plugins/pdk/go/taskworker`          | Background task processing           |
| `lifecycle`       | `plugins/pdk/go/lifecycle`           | Plugin initialization                |
| `scheduler`       | `plugins/pdk/go/scheduler`           | Scheduled task callbacks             |
| `websocket`       | `plugins/pdk/go/websocket`           | WebSocket event handlers             |
| `host`            | `plugins/pdk/go/host`                | Host service SDK (all services)      |
| `types`           | `plugins/pdk/go/types`               | Shared data types (tracks, artists, song refs) |
| `pdk`             | `plugins/pdk/go/pdk`                 | Low-level helpers (wraps extism/go-pdk: config, logging, memory) |

See the example plugins in [examples/](examples/) for complete usage patterns.

### Rust

```bash
# Build WebAssembly module
cargo build --release --target wasm32-wasip1

# Package as .ndp
zip -j my-plugin.ndp manifest.json target/wasm32-wasip1/release/plugin.wasm
```

#### Using Rust PDK

```toml
# Cargo.toml
[dependencies]
nd-pdk = { path = "../../pdk/rust/nd-pdk" }
extism-pdk = "1.2"
serde = { version = "1.0", features = ["derive"] }
serde_json = "1.0"
```

**Implementing capabilities with traits and macros:**

```rust
use nd_pdk::scrobbler::{Scrobbler, IsAuthorizedRequest, Error};
use nd_pdk::register_scrobbler;

#[derive(Default)]
struct MyPlugin;

impl Scrobbler for MyPlugin {
    fn is_authorized(&self, req: IsAuthorizedRequest) -> Result<bool, Error> {
        Ok(true)
    }
    fn now_playing(&self, req: NowPlayingRequest) -> Result<(), Error> { Ok(()) }
    fn scrobble(&self, req: ScrobbleRequest) -> Result<(), Error> { Ok(()) }
}

register_scrobbler!(MyPlugin);  // Generates all WASM exports
```

**Using host services:**

```rust
use nd_pdk::host::{cache, scheduler, library};

cache::set_string("my_key", "my_value", 3600)?;
scheduler::schedule_recurring("@every 5m", "payload", "task_id")?;
let libs = library::get_all_libraries()?;
```

See [pdk/rust/README.md](pdk/rust/README.md) for detailed documentation.

### Python (with extism-py)

```bash
# Build WebAssembly module (requires extism-py installed)
extism-py plugin.wasm -o plugin.wasm *.py

# Package as .ndp
zip -j my-plugin.ndp manifest.json plugin.wasm
```

There is no Python PDK, so call host services directly: import them from the `extism:host/user` namespace (e.g. `http_send`) with `@extism.import_fn`, and exchange JSON through Extism memory. Each function takes a JSON request and returns a JSON response with an `error` field on failure. For HTTP, send `{"request": {"method": "GET", "url": "..."}}` and read `result.statusCode` and `result.body` (base64). See [coverartarchive-py](examples/coverartarchive-py/) and [nowplaying-py](examples/nowplaying-py/).

### Using XTP CLI (Scaffolding)

Bootstrap a new plugin from a schema:

```bash
# Install XTP CLI: https://docs.xtp.dylibso.com/docs/cli

# Create a metadata agent plugin
xtp plugin init \
  --schema-file plugins/capabilities/metadata_agent.yaml \
  --template go \
  --path ./my-agent \
  --name my-agent

# Build and package
cd my-agent && xtp plugin build
zip -j my-agent.ndp manifest.json dist/plugin.wasm
```

See [capabilities/README.md](capabilities/README.md) for available schemas and scaffolding examples.

---

## Examples

See [examples/](examples/) for complete working plugins:

| Plugin                                                         | Language       | Capabilities  | Host Services                              | Description                    |
|----------------------------------------------------------------|----------------|---------------|--------------------------------------------|--------------------------------|
| [minimal](examples/minimal/)                                   | Go             | MetadataAgent | –                                          | Basic structure example        |
| [wikimedia](examples/wikimedia/)                               | Go             | MetadataAgent | HTTP                                       | Wikidata/Wikipedia integration |
| [coverartarchive-py](examples/coverartarchive-py/)             | Python         | MetadataAgent | HTTP                                       | Cover Art Archive              |
| [webhook-rs](examples/webhook-rs/)                             | Rust           | Scrobbler                                        | HTTP                                               | HTTP webhooks                  |
| [nowplaying-py](examples/nowplaying-py/)                       | Python         | Lifecycle, SchedulerCallback                     | Scheduler, SubsonicAPI                             | Periodic now-playing logger    |
| [library-inspector-rs](examples/library-inspector-rs/)         | Rust           | Lifecycle, SchedulerCallback                     | Library, Scheduler                                 | Periodic library stats logging |
| [crypto-ticker](examples/crypto-ticker/)                       | Go             | Lifecycle, SchedulerCallback, WebSocketCallback  | WebSocket, Scheduler                               | Real-time crypto prices demo   |
| [discord-rich-presence-rs](examples/discord-rich-presence-rs/) | Rust           | Scrobbler, SchedulerCallback, WebSocketCallback  | HTTP, WebSocket, Cache, Scheduler, Artwork, Config | Discord integration            |

---

## Security

Plugins run in a secure WebAssembly sandbox provided by [Extism](https://extism.org/) and the [Wazero](https://wazero.io/) runtime:

1. **Host Allowlisting** – Only explicitly allowed hosts are accessible via HTTP/WebSocket
2. **Limited File System** – Plugins cannot create symlinks inside a mount and `..` or absolute paths are rejected, though symlinks already present are followed. Library access requires the `library.filesystem` permission and is read-only unless an administrator grants write access; the `storage` permission grants a read-write directory private to the plugin
3. **No Network Listeners** – Plugins cannot bind ports
4. **Config Isolation** – Plugins only receive their own config section
5. **Memory Limits** – Controlled by the WebAssembly runtime
6. **User-Scoped Authorization** – Plugins with `subsonicapi`, `scrobbleRetriever`, `scrobbler`, or `auth` capabilities can only access, receive events for, or log in the users assigned to them through Navidrome's configuration
7. **Users Permission** – Plugins requesting user access must be explicitly configured with allowed users; sensitive data (passwords, emails) is never exposed

---

## Runtime Management

### Auto-Reload

With `AutoReload = true`, Navidrome watches the plugins folder and automatically detects when `.ndp` files are added, modified, or removed. When a plugin file changes, the plugin is disabled and its metadata is re-read from the archive.

If `AutoReload` is disabled, Navidrome needs to be restarted to pick up plugin changes.

### Enabling/Disabling Plugins

Plugins can be enabled/disabled via the Navidrome UI or the [`navidrome plugin` CLI](#command-line-interface). The plugin state is persisted in the database.

### Important Notes

- **In-flight requests** – When reloading, existing requests complete before the new version takes over
- **Config changes** – Changes to the plugin configuration in the UI are applied immediately
- **Cache persistence** – The in-memory cache is cleared when a plugin is unloaded