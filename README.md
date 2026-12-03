# Codex Five-Hour Quota Warmer

`codex-5h-quota-warmer` is a Go dynamic-library plugin for CLIProxyAPI. It sends one non-streaming OpenAI-compatible message through each enabled Codex OAuth credential at configured daily times. Each request uses the exact credential ID returned by `host.auth.list`. On CLIProxyAPI 8.1.7, this callback lists file-backed OAuth credentials and omits Codex API keys configured in YAML.

The plugin only selects credentials where all of the following are true:

- `provider` is `codex`;
- `disabled` is `false`;
- `id` is present.

The plugin reports `status` and `unavailable` in the selection log but does not use them to skip an enabled credential. CPA evaluates cooldown and availability for the configured warm-up model when the request is sent.

## Management UI

The plugin registers a browser resource at:

```text
/v0/resource/plugins/codex-5h-quota-warmer/status
```

Sign in to CLIProxyAPI's Management Center with **Remember password** enabled, then open **Codex Quota Warmer** in the sidebar or visit the resource on the same origin. The plugin reuses the remembered session for local management requests and does not store a separate key. Under **Daily schedule**, select **Add time**, choose a time in the configured time zone, and select **Save settings**. Leave the schedule empty to use **Run now** on demand. The dashboard shows the next scheduled pings, per-account results, and the activity log.

The page updates the plugin-owned settings through CLIProxyAPI's configuration endpoint and preserves host-owned settings such as `enabled` and `priority`.

## Configuration

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    codex-5h-quota-warmer:
      enabled: true
      priority: 1
      model: "gpt-5.6-luna"
      prompt: "Reply with exactly: quota window activated"
      timezone: "Asia/Singapore"
      max_log_entries: 200
      state_file: "plugins/state/codex-5h-quota-warmer.json"
      schedules:
        - id: "morning-05"
          at: "05:00"
          enabled: true
        - id: "morning-10"
          at: "10:00"
          enabled: true
        - id: "afternoon-15"
          at: "15:00"
          enabled: true
```

Each enabled schedule uses the configured IANA time zone and adds a pseudorandom delay of 1–10 minutes to each daily occurrence. The delay is stable for that occurrence across restarts. If two rows land on the same minute, one run covers both. On a daylight-saving transition, the scheduler skips a time that does not occur and chooses one occurrence of a repeated time. A new schedule starts at its next daily time. Use `schedules: []` to set the first schedule from the dashboard. Duplicate enabled times are rejected.

If CLIProxyAPI or its host was offline at the scheduled time, the plugin attempts the latest pending ping once when it resumes. The activity log marks runs delayed by at least a minute as `schedule.caught_up`. The plugin saves the next scheduled time before dispatching each scheduled ping so a restart does not replay it. Scheduled pings require writable history storage.

The plugin writes the latest run, per-credential results, and up to `max_log_entries` log entries to `state_file` using a temporary file and replacement (atomic on Unix). The file is created with owner-only permissions. The default path uses the operating system's user configuration directory. For Docker, set `state_file` to a path on a persistent volume, such as a writable path under the mounted plugin directory shown above. The Management key, credential tokens, raw upstream errors, credential IDs and labels are not stored there. Saved results use per-run credential numbers; live authenticated results can still display labels. State files must be JSON files directly within `plugins/state` or the default plugin configuration directory. Existing custom paths outside these directories must be migrated by the deployment operator. History from releases before persistent state was added remains available only in the host logs.

Use the Management UI to add, edit, enable, or delete rows. The same operations are possible through CLIProxyAPI's standard endpoint:

```text
GET /v0/management/plugins/codex-5h-quota-warmer/config
PATCH /v0/management/plugins/codex-5h-quota-warmer/config
```

## Plugin Management API

All routes below require the CPA Management key.

```text
GET  /v0/management/plugins/codex-5h-quota-warmer/status
POST /v0/management/plugins/codex-5h-quota-warmer/run
GET  /v0/management/plugins/codex-5h-quota-warmer/logs
```

`POST /run` starts one manual pass. A simultaneous automatic or manual pass returns HTTP 409. Manual starts are limited to one per minute (HTTP 429). Configuration limits are 48 schedule rows, a 4096-byte prompt, a 256-byte model name and a 64-byte schedule ID. A run rejects more than 1000 eligible credentials. The bounded persistent log records configuration updates, each planned and triggered schedule, run starts, credential selection counts and skip reasons, each credential result, and run completion. The plugin sends schedule, selection, result, failure, and completion events to the host logger through `host.log` with allowlisted diagnostic fields only; credential IDs, labels and raw upstream errors are omitted. Selection logs include disabled and missing-ID skip counts, plus the unavailable and inactive counts among credentials sent to CPA. A run with zero eligible credentials produces a warning and completion log with `credential_count: 0`. A storage failure appears in the status response and the host log.

## Build and Install

From this repository on Linux, build the shared library:

```bash
cd go
go build -buildmode=c-shared -o ../codex-5h-quota-warmer.so .
```

Install `codex-5h-quota-warmer.so` into the proxy server's `plugins/linux/$(go env GOARCH)/` directory, then enable the plugin using the configuration above and restart the proxy server. Use `.dylib` on macOS and `.dll` on Windows. The dynamic-library basename must remain `codex-5h-quota-warmer` so it matches `plugins.configs.codex-5h-quota-warmer`.

GitHub Releases provide platform ZIP files named `codex-5h-quota-warmer_<version>_<goos>_<goarch>.zip` and a `checksums.txt` file. Each ZIP contains the dynamic library at its root. Tagged releases are built for Linux amd64/arm64, macOS amd64/arm64, and Windows amd64.

## Security and deployment

This is a **native in-process plugin**, not a sandboxed service. It has the same operating-system permissions as CLIProxyAPI. Build from a reviewed, pinned commit and do not automatically update native plugins. Run the host as a non-root user; protect the management and resource paths using network access control and HTTPS, and protect the plugin binaries and state directories from modification by untrusted users. The operator controls the working directory and trusted state-directory roots; those roots and their parents must not be writable by untrusted users. Keep any required writable mounts minimal. The host remains responsible for authentication, upstream transport, token refresh and model-execution timeouts. The plugin does not independently cancel a blocked host callback. Release checksums are not source-to-binary attestations. Test the plugin in a disposable CLIProxyAPI instance before production use.

Old state files may contain credential identifiers until successfully rewritten. Old browser tabs and old server logs may still contain legacy data; close old tabs, review log retention and rotate the management key if it may have been exposed.
