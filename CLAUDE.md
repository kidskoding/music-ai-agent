# music-ai-agent

A terminal DJ for Spotify. It watches what's playing, gets each track's energy and valence from ReccoBeats, and keeps one track queued from the listener's top tracks that sounds close to the last few. Gemini optionally makes the final pick. Every track played is logged to SQLite, or to Databricks when configured.

## Commands

Tools come from devenv (`devenv shell`).

```sh
go build ./...
go test -race ./...
go vet ./...
golangci-lint run ./...
gofmt -l .
alejandra --check devenv.nix
```

CI runs all of these, so run them before pushing.

## Layout

- `main.go`: reads flags and env, opens the store, logs in to Spotify and starts the DJ.
- `internal/dj`: the polling loop. Skip detection, one pick queued at a time, the event log.
- `internal/agent`: `Track`, `Features` and moods, and `Memory`, which ranks candidates by distance to the last three tracks.
- `internal/spotify`: PKCE login with a saved, refreshed token, and the Web API calls.
- `internal/reccobeats`: audio features by Spotify ID, batched by 40 and cached.
- `internal/gemini`: picks from the shortlist with a response schema whose enum is the candidate IDs.
- `internal/store`: one `database/sql` store over SQLite (modernc, no cgo) or Databricks.

## Code

- Every line should earn its place. Leave out anything the code doesn't need.
- Write a comment only when it explains a why the code can't show, in a line or two.
- Tests never call Spotify, ReccoBeats or Gemini. Run the real clients against `httptest` fakes, like the ones in `internal/dj/session_test.go`.
- Spotify closed audio features, recommendations and several other endpoints to new apps. Check an endpoint still works for development-mode apps before using it.
- Match the code around you in naming, error handling and tests.

## Tooling

- Declare tools in `devenv.nix`. Format Nix with alejandra, never nixfmt.

## Pull requests

- Never push to master. Every change goes through a small PR from its own branch, stacked when one builds on another.
- Commits follow Conventional Commits.
