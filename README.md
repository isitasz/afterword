# Afterword

a cloud-based media manager tracking books, games, movies & anime, featuring an automated ELT pipeline (PostgreSQL + dbt) for analytical modeling. 

this project marks the evolution of a local c# desktop application (which originally exported static json logs) into a fully decoupled, api-first web architecture backed by postgresql. it is designed from the ground up to serve as a foundation for an automated data engineering pipeline (elt) and habit analytics platform.


## Roadmap

### V1 — online catalog

first release · functional MVP

- [x] **connect the API to neon:** persist data in PostgreSQL instead of local JSON files.
- [x] **build a web API:** routes to read and manage books, games, movies, and anime.
- [x] **build the web interface:** public catalog and `/admin` panel with login, title search through external APIs, forms, editing, deletion, and API key settings.
- [x] **migrate the old catalogs:** records imported from the JSON files are stored in Neon; review the counts for each category before launch.
- [x] **complete the catalog scope:** category pages and logged consumption history.
- [x] **deploy and validate:** host the API and website and validate the complete workflow.

**launch criteria:** ; the API, admin panel, and public catalog are deployed. you can create, edit, and delete media through the browser. catalog changes made through the admin panel trigger a new Vercel deployment so the public static catalog can be refreshed. the data remains available even when the free API service is suspended.

**status:** complete.

### V2 — history and watchlist

turn the catalog into a source of historical data.

- a separate waitlist and progress view for each media category.
- manual queue ordering.
- dates for adding, starting, and completing an item.
- history of status changes.
- ratings and progress tracking, depending on the category.
- initial statistics: waiting time, items completed per year, and genre distribution.

**launch criteria:** the system can answer not only what you are currently consuming, but also how your habits change over time.

**status:** tracking views and status transitions implemented; history and queue ordering remain planned.

### V3 — data engineering pipeline

deepen the development.

- ingest metadata from external APIs.
- store the raw data received.
- transform data with SQL and dbt.
- build analytical fact and dimension tables.
- add data quality tests.
- run the pipeline automatically.
- document the architecture and technical decisions.

**launch criteria:** there is a reproducible ingestion and transformation workflow, not just manually run SQL queries.

**status:** not yet started.

### V4 — analytics and refinement

optional improvements.

- annual dashboards and comparisons across categories.
- analysis of genre distribution and how it changes over time.
- median waitlist time and the share of items started after different periods.
- pipeline monitoring and logs.
- query optimization, integration tests, and security improvements.
- add orchestration tools if there is a clear need for them.

**completion criteria:** the application and pipeline are documented, tested, and ready to present.

**status:** not yet started.

## How the project works

| part | technology | responsibility |
| --- | --- | --- |
| Website and admin panel | HTML, CSS, and JavaScript | public catalog and `/admin` area |
| API | Go and `net/http` | admin login, external API integrations, and read/write operations |
| database | neon PostgreSQL and pgx | books, games, movies, anime, and API key settings |
| published website | vercel | serves the pages and the static catalog snapshot |
| published API | render | handles admin operations and accesses Neon |

the website and admin panel are in english; reviews are displayed in the language in which they were written.

the catalog keeps separate tables for each category. Personal tracking lives in `media_tracking`, keyed by category and the existing catalog ID, so a status change does not create another media record. The additive migration is `Migrations/001_media_tracking.sql`; startup applies the same idempotent schema setup. Existing catalog rows are unchanged.

### personal tracking: `/currently` and `/espera`

The home page links to a public **currently** page and a **waitlist** page headed **not finished**. Anyone can view the lists and choose a random waitlist item. The waitlist keeps its category columns and full cards. Currently shows separate rows for anime, games, and books with cover and title only. Items remain in the order they were added. In `/admin`, the **tracking** section can add a title directly and move books, anime, and games among `waitlist`, `in_progress` (started but not finished), and `currently` (actively reading, watching, or playing). Movies stay on the waitlist until they are ready to add to reviews. Numeric progress is available only for books and anime; games can be marked currently without a counter. Removing an item leaves catalog entries intact. Waitlist entries save their title immediately; cover and metadata lookups run in the background and fill in when available. Movie genres are requested in English; book details show only author and pages. Games show genre and the Brazilian Steam price when an exact Steam match is available. Use **refresh book, movie, and game details** to update existing entries after metadata rules change; anime metadata is left alone.

### static catalog and tracking snapshots

for deployment, a script requests all four catalogs and the tracking list from the API and generates static JSON files. the tracking JSON is served without CDN caching so each completed deployment becomes visible immediately. the script also copies book covers stored in PostgreSQL into static files for the deployment. the cover images themselves are stored as image data (bytes in `BYTEA`), not as local file paths.

after a catalog item or tracking entry is created, edited, deleted, or moved among waitlist, in progress, and currently, the API schedules a static snapshot deployment. Changes made within the same minute are grouped into one deployment. Vercel builds updated snapshots, while the previous deployment remains available. public browsing does not need to call the API. the admin panel and the build process still use it. Render logs the Vercel deployment job ID and state only when the hook returns a valid job; the Vercel deployment log confirms whether snapshot generation finished.

games, movies, and anime use image URLs provided by external APIs. the catalog stores those URLs with the metadata instead of copying the images into the database.

## Run locally

### requirements

- Go 1.25 or newer.
- access to a PostgreSQL database (preferably on neon).

### configuration

1. copy `configuration.example.json` to `configuration.json`. the local file is ignored by Git. set `Admin.Username` and `Admin.Password`.
2. set `NEON_CONNECTION_STRING` as a system environment variable. do not put the connection string in `Database.cs` or commit it to GitHub.
3. to save API keys through the admin panel, set `APP_SETTINGS_ENCRYPTION_KEY` to a Base64-encoded 32-byte key. it can also be set as `AppSettingsEncryptionKey` in your local `configuration.json`. if API keys are already encrypted in the database, use the same key that was used to save them.

to generate a new key in PowerShell:

```powershell
[Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
```

run the API and serve the local frontend:

```powershell
$env:ASPNETCORE_ENVIRONMENT = "Development"
go run ./cmd/afterword
```

The API listens on port `10000` by default (`PORT` can override it). Open `http://localhost:10000/` for the catalog, `/admin` for the admin panel, and `/espera` for tracking. Local development reads the same `configuration.json` and `NEON_CONNECTION_STRING` settings as the previous API.

Run the Go unit tests with `go test ./...`.

## Deployment: GitHub, Render, Vercel, and Neon

1. **gitHub:** push the project code. `.gitignore` excludes local configuration, secrets, generated files, the temporary folder, and the old Avalonia files. `configuration.example.json` contains only empty fields and can be committed.
2. **render:** redeploy the existing service from `render.yaml`. The Dockerfile now builds and runs Go. Keep the current `NEON_CONNECTION_STRING`, `Admin__Username`, `Admin__Password`, `APP_SETTINGS_ENCRYPTION_KEY`, and `VERCEL_DEPLOY_HOOK` values. In particular, keep the existing encryption key: Go reads the existing AES-GCM encrypted keys from Neon using the same key, nonce, and authentication-tag fields. No secret rename or data migration is needed for the language switch.
3. **vercel:** import the same repository with the framework preset set to **Other**. The root `vercel.json` configures the static output (`wwwroot`) and proxies `/api/*` to the Render service. The snapshot build reads the API origin from that same `/api` rewrite, so no separate API-origin environment variable is needed. If the Render service URL changes, update the rewrite destination in `vercel.json`.
4. **move the external API keys:** the keys in your local `configuration.json` are not sent to GitHub or copied to Render. After the website is deployed, open `/admin`, sign in, and select the gear-shaped **Settings** tab. Copy `ExternalApis.GoogleBooksApiKey`, `ExternalApis.TmdbApiKey`, and `ExternalApis.RawgApiKey` from your private local `configuration.json` into their matching fields, then save. The API encrypts the keys and stores them in Neon. Before saving, make sure `APP_SETTINGS_ENCRYPTION_KEY` is set on Render. The fields stay blank after saving; the status beside each field shows whether a key is configured. Do not put these API keys in `vercel.json`, GitHub, or Vercel environment variables.
5. **automatic updates:** create a Deploy Hook for the production branch in the Vercel project's Git settings. Then add its URL manually as `VERCEL_DEPLOY_HOOK` in the Render service's environment variables. This URL is secret and must not be committed to GitHub.
6. **validation and backups:** open the deployed catalogs, test admin login and CRUD operations, confirm that a write triggers a new deployment, and configure a database backup plan.

The ASP.NET cookie cannot be validated by the Go API. On the first visit after deploy, sign in again once; the Go API then issues the `afterword.admin` session cookie. The configured username and password stay the same.

### Low-cost hosting notes

Vercel's Hobby plan is free for personal projects. Render's free web services sleep after 15 minutes without inbound traffic and take about a minute to wake, so the first admin login or tracking request after idle may appear stuck while the API starts. That delay is a hosting cold start, not by itself evidence that the password check is broken. Keeping the static site on Vercel and Neon for PostgreSQL preserves the existing low-cost setup. One free alternative to compare for the API is Koyeb: its free instance sleeps after an hour, but is limited to 512 MB RAM / 0.1 vCPU and only Frankfurt or Washington, D.C.; Koyeb describes this tier as for previews and hobby projects. This may mean fewer wake-ups, with a latency and resource tradeoff. An always-on Render instance requires paid compute. [Vercel Hobby plan](https://vercel.com/docs/plans/hobby), [Render free web service limitations](https://render.com/docs/free), [Koyeb instance limits](https://www.koyeb.com/docs/reference/instances).

### Language direction

The deployed API is Go. It keeps the existing route paths and JSON field names so the frontend, Vercel snapshot build, and current Render secrets continue to work. The old `.NET` project files remain in the repository as migration history; the Docker deployment does not build or run them.

## Security and local files

- `configuration.json`, connection strings, passwords, API keys, `APP_SETTINGS_ENCRYPTION_KEY`, and `VERCEL_DEPLOY_HOOK` must not be committed to the repository.
- The API keys in local `configuration.json` are not automatically available to the hosted API. Copy them through `/admin` → **Settings** after deployment; the panel encrypts them before storing them in Neon.
- `APP_SETTINGS_ENCRYPTION_KEY` is the separate encryption key used by the server to protect API keys in Neon. Keep it in the Render environment, not in Vercel or GitHub.
- `wwwroot/catalog-data/` is generated during deployment and is also excluded from Git.

## API routes

| Method | Route | Action |
| --- | --- | --- |
| GET | `/api/health` | Checks whether the API is online |
| GET | `/api/books` and `/api/books/{id}` | Lists or retrieves books |
| GET | `/api/books/{id}/cover` | Returns a cover stored in the database |
| POST / PUT / DELETE | `/api/books[/{id}]` | Creates, edits, or deletes a book; login required |
| POST | `/api/books/{id}/cover/refresh` | Fetches and stores a new cover; login required |
| GET | `/api/games[/{id}]` | Lists or retrieves games |
| POST / PUT / DELETE | `/api/games[/{id}]` | Creates, edits, or deletes a game; login required |
| GET | `/api/movies[/{id}]` | Lists or retrieves movies |
| POST / PUT / DELETE | `/api/movies[/{id}]` | Creates, edits, or deletes a movie; login required |
| GET | `/api/animes[/{id}]` | Lists or retrieves anime |
| POST / PUT / DELETE | `/api/animes[/{id}]` | Creates, edits, or deletes an anime; login required |
| POST | `/api/admin/login` | Starts an admin session |
| GET | `/api/admin/session` | Checks the current session |
| POST | `/api/admin/logout` | Ends the session |
| GET / PUT | `/api/admin/settings` | Reads and saves API key settings |
| GET | `/api/tracking` | Lists tracked catalog and standalone waitlist items in each tracking status |
| GET | `/api/tracking/random/{category}` | Selects a random waitlist item in one category |
| POST | `/api/tracking/{category}` | Adds a standalone title to a category waitlist and looks up available metadata; admin session required |
| POST | `/api/tracking/refresh-metadata` | Refreshes waitlist details for books, movies, and games; admin session required |
| PUT | `/api/tracking/{category}/{mediaId}` | Moves an item among `waitlist`, `in_progress`, and `currently`, or updates progress; books and anime can exceed the estimated total; admin session required |
| DELETE | `/api/tracking/{category}/{mediaId}` | Removes an item from tracking without deleting a catalog entry; admin session required |

