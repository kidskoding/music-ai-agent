# music-ai-agent

A DJ for your Spotify account that runs in the terminal.

Start it, play something on Spotify, and it keeps the next track queued. It picks from your own top tracks, choosing ones that sound close to what you've been listening to, so a quiet evening stays quiet and a workout playlist keeps its energy. When you skip a track, it notices and leaves that track out for the rest of the session and the week after. With a Gemini API key, Gemini makes the final choice from the closest tracks and tells you why. A session looks like this:

```
21:14:02  playing      Holocene · Bon Iver  (relaxed, energy 0.21)
21:14:03  queued       Pink Moon · Nick Drake  (relaxed, energy 0.18)
                       Another hushed acoustic track, so the mood holds.
21:17:40  playing      Pink Moon · Nick Drake  (relaxed, energy 0.18)
21:17:41  queued       Fourth of July · Sufjan Stevens  (relaxed, energy 0.24)
                       Soft and sparse like Holocene, without repeating an artist.
21:18:05  skipped      Pink Moon · Nick Drake
21:18:05  playing      Fourth of July · Sufjan Stevens  (relaxed, energy 0.24)
21:18:06  queued       Flume · Bon Iver  (relaxed, energy 0.20)
                       Pink Moon didn't land, so back to something closer to Holocene.
```

Each track is logged when the next one starts, to a local SQLite file or to a Databricks table if you'd rather analyze your listening there.

## Install

You need Go 1.26 or newer and a Spotify Premium account. Spotify only lets apps add to the queue for Premium listeners.

```sh
go install github.com/kidskoding/music-ai-agent@latest
```

Then create a Spotify app for it:

1. Open the [Spotify developer dashboard](https://developer.spotify.com/dashboard) and create an app.
2. Add `http://127.0.0.1:8888/callback` as a redirect URI and tick Web API.
3. Copy the app's client ID. You don't need the client secret.

A new app starts in development mode, where Spotify requires the app's owner to have Premium and only lets in users you add on the app's User Management page. That's fine for using it yourself.

## Run it

```sh
export SPOTIFY_CLIENT_ID=your-client-id
music-ai-agent
```

The first time, it prints a link. Open it, log in to Spotify and approve the app. The login is saved, so later runs start right away. Then play something on any device. Ctrl+C stops it.

| Flag | What it does |
|------|--------------|
| `-dry-run` | Shows what it would queue without touching your queue |
| `-interval` | How often it checks what's playing. Defaults to `10s` |

It also reads a `.env` file in the directory you run it from.

| Variable | Required | What it does |
|----------|----------|--------------|
| `SPOTIFY_CLIENT_ID` | Yes | Your Spotify app's client ID |
| `SPOTIFY_REDIRECT_URI` | No | Defaults to `http://127.0.0.1:8888/callback`. Must match the app's settings |
| `GEMINI_API_KEY` | No | Lets Gemini choose the next track and explain it. Get one from [Google AI Studio](https://aistudio.google.com/apikey). `GOOGLE_API_KEY` works too |
| `GEMINI_MODEL` | No | The model to use. Defaults to `gemini-3.8-flash` |
| `DATABRICKS_HOST` | No | Your workspace host, such as `dbc-1234.cloud.databricks.com`. Logs to Databricks instead of SQLite |
| `DATABRICKS_HTTP_PATH` | With host | The SQL warehouse's HTTP path |
| `DATABRICKS_TOKEN` | With host | A personal access token |
| `DATABRICKS_TABLE` | No | The table to log to, optionally as `catalog.schema.table`. Defaults to `agent_events` |

Gemini also works through Vertex AI: set `GOOGLE_GENAI_USE_VERTEXAI=true`, `GOOGLE_CLOUD_PROJECT` and `GOOGLE_CLOUD_LOCATION` instead of the API key.

The login and the SQLite log live in `~/.config/music-ai-agent` on Linux and `~/Library/Application Support/music-ai-agent` on macOS. To see what you skipped most on Linux (swap in the macOS path on a Mac):

```sh
sqlite3 ~/.config/music-ai-agent/events.db \
  "SELECT track_name, count(*) FROM agent_events WHERE skipped GROUP BY track_name ORDER BY 2 DESC LIMIT 10"
```

## How it works

Spotify stopped giving new apps its audio features (energy, valence, tempo) in November 2024. music-ai-agent gets them from [ReccoBeats](https://reccobeats.com) instead, a free API that looks tracks up by their Spotify ID and needs no key.

Energy and valence both run from 0 to 1: energy is how intense a track feels, valence how positive. Together they give each track a mood:

| Mood | Valence | Energy |
|------|---------|--------|
| happy | above 0.6 | above 0.5 |
| relaxed | above 0.6 | 0.5 or less |
| tense | below 0.4 | above 0.5 |
| sad | below 0.4 | 0.5 or less |
| neutral | 0.4 to 0.6 | any |

When a new track starts, the agent averages the sound of the last three, then ranks your top tracks from the last month and the last six months by how close they are to that average. Tracks you skipped are left out, and so are the last 20 that played, unless nothing else is left. Without Gemini it picks at random among the closest few, so the same evening doesn't always play out the same way. With Gemini it sends the 12 closest along with what just played, and Gemini answers with one of them and a reason. If Gemini fails, it falls back to picking on its own.

A track counts as skipped when it changes with more than one check interval, plus five seconds of slack, left to play. The agent only keeps one pick in your queue at a time, so skipping doesn't pile up tracks behind you.

```
main.go               reads the config, logs in and starts the DJ
internal/dj           the loop: watch, detect skips, queue the next track
internal/agent        tracks, moods and the session memory that ranks them
internal/spotify      the Spotify login and Web API calls
internal/reccobeats   energy and valence from ReccoBeats
internal/gemini       asks Gemini to choose from the shortlist
internal/store        the event log in SQLite or Databricks
```

## Development

The tools come from [devenv](https://devenv.sh). Run `devenv shell` to get Go, golangci-lint and alejandra, or use your own Go 1.26 or newer.

```sh
go run . -dry-run
go test -race ./...
golangci-lint run ./...
```

The tests never call Spotify, ReccoBeats or Gemini. They run the real clients against fake servers, and one test plays a whole session through the DJ with a real SQLite log. CI runs alejandra, gofmt, go vet, golangci-lint and the tests on every pull request.

## License

[MIT](LICENSE)
