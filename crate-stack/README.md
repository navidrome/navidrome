# Crate discovery

## Quick start

Use a local Docker engine with Compose v2 that supports `up --wait`, Bash,
curl and OpenSSL. Start Docker, then run from the repository root.

```sh
./run.sh
```

The first run downloads images, builds the bridge, importer and Node 24
development server, and creates the database and music folders. No host
Go, Node.js or Python installation is needed. Open [Crate](http://127.0.0.1:4533/)
and create the first Navidrome admin account when prompted. Add audio to
`music/`. Sign in with your existing account if you already have one.

```sh
./run.sh status
./run.sh stop
./run.sh
```

Stopping keeps the containers, volumes, settings, `data/dev/` database and
`music/` library. Rerun the launcher after changing dependencies or settings.
Edits to `ui/src/` reload automatically. The launcher reuses a matching
`crate-api` container and a running host Crate Vite server. Stop a separately
started host Vite server yourself when finished. This setup supports one
checkout per Docker host.

The local ports are 4533 for the UI, 4633 for Navidrome, 4833 for the
discovery bridge and 4834 for AudioMuse. Keep them on localhost. The AudioMuse
wizard is unauthenticated until you complete setup. A standalone production
build needs a same-origin proxy for `/crate/`.

The launcher generates a private file at `~/.config/crate/stack.env` (or
`$XDG_CONFIG_HOME/crate/stack.env`). Keep the generated database password
and API keys private and preserve them across upgrades. Avoid sharing the
output of Docker inspect or Compose config.

## Soulseek and imports

Set `SLSKD_SLSK_USERNAME` and `SLSKD_SLSK_PASSWORD` in that file to your
Soulseek credentials. Use single quotes for literal dollar signs. Rerun
`./run.sh`, then choose Reconnect if needed. No peer port is
published, so some peers may be unreachable. No library folders are shared.

## Home and unified search

[Home](http://127.0.0.1:4533/#/home) is the default unless you saved another
view in Personal settings. Its daily mix rotates through recent plays,
favourites, frequent plays and new tracks in the selected libraries.
Choose an artist under Discover new releases to look for recordings
released in the past 365 days. Opening Home alone sends no artist names
to the catalogue.

Search from Home or Discover for local songs, albums and artists. Admin
searches also send the submitted text to MusicBrainz for metadata. When
it is busy or unreachable, Crate queries iTunes and labels those results.
Cover images may load from the Cover Art Archive or iTunes. Local results
remain playable during an outage.

## Downloading and storage

**Find on Soulseek** immediately sends the displayed query or recording
to peers. Use Refresh results for late replies. Crate ranks unlocked audio
by FLAC first, then reported bitrate, available upload slot, queue length
and upload speed. Confirm permission before downloading. Offers expire after
ten minutes. The bridge checks the library for matching filenames or artist
and title, and checks existing transfers by filename and size. Unusual
filenames and alternate versions can affect matching. slskd handles retries
and partial resumes according to its own settings.

The importer reads completed downloads from the Docker inbox volume.
Beets queries MusicBrainz using track metadata, writes strong matches to a
copy and keeps existing tags for ambiguous matches. If a MusicBrainz release
ID is available and the copy has no embedded art, Crate tries to embed a
front cover from the Cover Art Archive. The importer publishes
to `music/Crate/` without replacing existing files. Navidrome's folder
watcher picks them up. Use a manual scan if needed. The Downloads tab shows
transfer progress, estimated time remaining when a speed is available,
the last 50 import outcomes and disk usage. The importer reports storage
about once a minute. Each new download is checked against the latest reported
free space for two copies plus a 512 MiB reserve. This is an estimate and
does not account for concurrent transfers. Set `CRATE_RESERVE_MB` in
`stack.env` and run `./crate-stack/stack up -d bridge` to adjust it. Original files remain
in the inbox and consume disk space. Inspect them with
`./crate-stack/stack exec importer ls -R /downloads`. A changed file gets
a new import attempt. Existing destination paths are marked as duplicates.

## Smart radio

1. Open [AudioMuse setup](http://127.0.0.1:4834/setup) and select Navidrome.
   Use `http://crate-api:4533` as the server URL. Supply a Navidrome account
   or OpenSubsonic API key with access to the library.
2. Choose an AudioMuse login. In the AudioMuse authentication section set
   **API token** to the generated `MUSE_TOKEN` value from the private file.
3. Finish setup and run a library analysis. Repeat after adding music.
4. Search by song title in Smart radio and choose Play radio. Crate asks
   AudioMuse for similar track IDs and plays them through Navidrome. If
   AudioMuse is unavailable or has no matches, Crate tries a local artist mix.

## Maintenance

`./crate-stack/stack ps` lists the services. `./crate-stack/stack stop`
stops the discovery services. `./crate-stack/stack up -d --build` restarts
them. Preserve the Docker volumes to keep analysis, transfers and import
history. Run `cd crate-stack && python3 -B -m unittest -v` for the bridge
and importer tests.
