# Suwayomi-Server Docker Container

|                                                                                                                                                                                                                                                   Status                                                                                                                                                                                                                                                    |                                                                                                                             Stable                                                                                                                              |                                                                                                                             Preview                                                                                                                              |                                                                      Discord Support                                                                       |
|:-----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------:|:---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------:|:----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------:|:----------------------------------------------------------------------------------------------------------------------------------------------------------:|
| [![Build Docker Images](https://github.com/Suwayomi/Suwayomi-Server-docker/actions/workflows/build_container_images.yml/badge.svg)](https://github.com/Suwayomi/Suwayomi-Server-docker/actions/workflows/build_container_images.yml) | [![Latest](https://img.shields.io/badge/dynamic/json?url=https://github.com/Suwayomi/Suwayomi-Server-docker/raw/main/scripts/tachidesk_version.json&label=version&query=$.stable&color=blue)](https://github.com/orgs/suwayomi/packages/container/package/suwayomi-server/) | [![Preview](https://ghcr-badge.egpl.dev/suwayomi/suwayomi-server/latest_tag?color=%231183c3&ignore=preview&label=version&trim=)](https://github.com/orgs/suwayomi/packages/container/package/suwayomi-server) | [![Discord](https://img.shields.io/discord/801021177333940224.svg?label=discord&labelColor=7289da&color=2c2f33&style=flat)](https://discord.gg/DDZdqZWaHA) |

Run [Suwayomi-Server](https://github.com/Suwayomi/Suwayomi-Server) inside docker container as non-root user. The server will be running on http://localhost:4567 open this url in your browser.

Docker Releases - https://github.com/Suwayomi/Suwayomi-Server-docker/pkgs/container/suwayomi-server

Dockerfile - https://github.com/Suwayomi/Suwayomi-Server-docker

_**Suwayomi data location - /home/suwayomi/.local/share/Tachidesk**_

Docker images are mutli-arch (linux/amd64, linux/arm64/v8, linux/ppc64le, linux/s390x, linux/riscv64) and has small size based on Ubuntu linux.

Logs are sent to stdout.
This allows docker to manage the logs; view them using `docker logs --tail=1000 <container name>` or if using the docker-compose file `docker compose logs --tail=1000 suwayomi`.
By default, docker stores logs indefinitely, you can [set up logging globally](https://docs.docker.com/engine/logging/configure/) or edit the [compose file with a logging driver](https://docs.docker.com/reference/compose-file/services/#logging).

### Docker compose

Use the template [docker-compose.yml](./docker-compose.yml) in this repo for creating and starting tachidesk docker container.

### Podman Quadlet

Use the template [suwayomi-server.container](./suwayomi-server.container) in this repo for creating and starting Suwayomi as a rootless Podman container.

# Environment Variables

> [!CAUTION]
> Providing an environment variable will <b>overwrite</b> the current setting value when starting the container.

> [!Tip]
> Most of the time you don't need to use environment variables, instead settings can be changed during runtime via the webUI. (which will be rendered useless when providing an environment variable)

> [!Tip]
> Passwords can be provided as files, by appending `_FILE` to the variable name. For example, you can set `SOCKS_PROXY_PASSWORD_FILE=/path/to/myfile` to have Suwayomi use the content of "myfile" as socks proxy password.

> [!NOTE]
> See [server-reference.conf](https://github.com/Suwayomi/Suwayomi-Server/blob/master/server/src/main/resources/server-reference.conf) in the [Suwayomi-Server](https://github.com/Suwayomi/Suwayomi-Server) repository for the default values

There are a number of environment variables available to configure Suwayomi:

|                Variable                 |             Server Default             |                                                                                                       Description                                                                                                        |
|:---------------------------------------:|:--------------------------------------:|:------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------:|
|                 **TZ**                  |               `Etc/UTC`                |                                                                                        What time zone the container thinks it is.                                                                                        |
|               **BIND_IP**               |               `0.0.0.0`                |                                                                 The interface to listen on, inside the container. You almost never want to change this.                                                                  |
|              **BIND_PORT**              |                 `4567`                 |                                                                                            Which port Suwayomi will listen on                                                                                            |
|         **SOCKS_PROXY_ENABLED**         |                `false`                 |                                                                                   Whether Suwayomi will connect through a SOCKS5 proxy                                                                                   |
|         **SOCKS_PROXY_VERSION**         |                  `5`                   |                                                                                              The version of the SOCKS proxy                                                                                              |
|          **SOCKS_PROXY_HOST**           |                  ` `                   |                                                                                             The TCP host of the SOCKS proxy                                                                                              |
|          **SOCKS_PROXY_PORT**           |                  ` `                   |                                                                                               The port of the SOCKS proxy                                                                                                |
|        **SOCKS_PROXY_USERNAME**         |                  ` `                   |                                                                                        The username to log in to the SOCKS proxy                                                                                         |
|        **SOCKS_PROXY_PASSWORD**         |                  ` `                   |                                                                                        The password to log in to the SOCKS proxy                                                                                         |
|              **AUTH_MODE**              |                 `none`                 |                                                           Whether Suwayomi requires a login to get in. `none` or `basic_auth` or `simple_login` or `ui_login`                                                            |
|            **AUTH_USERNAME**            |                  ` `                   |                                                                                            The username to log in to Suwayomi                                                                                            |
|            **AUTH_PASSWORD**            |                  ` `                   |                                                                                            The password to log in to Suwayomi                                                                                            |
|            **JWT_AUDIENCE**             |         `suwayomi-server-api`          |                                                                                          The JWT Audience of the ui_login token                                                                                          |
|          **JWT_TOKEN_EXPIRY**           |                  `5m`                  |                                                                             The JWT access token expiry timeout, in ISO-8601 Duration format                                                                             |
|         **JWT_REFRESH_EXPIRY**          |                 `60d`                  |                                                                            The JWT refresh token expiry timeout, in ISO-8601 Duration format                                                                             |
|                **DEBUG**                |                `false`                 |                                                                         If extra logging is enabled. Useful for development and troubleshooting.                                                                         |
|            **MAX_LOG_FILES**            |                  `31`                  |                                                                               The max number of days to keep files before they get deleted                                                                               |
|          **MAX_LOG_FILE_SIZE**          |                 `10mb`                 |                                                        The max size of a log file - Possible values: 1 (bytes), 1KB (kilobytes), 1MB (megabytes), 1GB (gigabytes)                                                        |
|         **MAX_LOG_FOLDER_SIZE**         |                `100mb`                 |                                                   The max size of all saved log files - Possible values: 1 (bytes), 1KB (kilobytes), 1MB (megabytes), 1GB (gigabytes)                                                    |
|           **WEB_UI_ENABLED**            |                 `true`                 |                                                                                            If the server should serve a webUI                                                                                            |
|            **WEB_UI_FLAVOR**            |                `WebUI`                 |                                                                                                   `WebUI` or `Custom`                                                                                                    |
|           **WEB_UI_CHANNEL**            |                `stable`                |                                                  "bundled" (the version bundled with the server release), "stable" or "preview" - the webUI version that should be used                                                  |
|       **WEB_UI_UPDATE_INTERVAL**        |                  `23`                  |                                                   Time in hours - 0 to disable auto update - range: 1 <= n < 24 - how often the server should check for webUI updates                                                    |
|           **DOWNLOAD_AS_CBZ**           |                `false`                 |                                                                               Whether Suwayomi should save the manga to disk in CBZ format                                                                               |
|        **DOWNLOAD_CONVERSIONS**         |                  `{}`                  |                         Image download conversions, please see [the wiki](https://github.com/Suwayomi/Suwayomi-Server/wiki/Configuring-Suwayomi%E2%80%90Server#downloader) for more information.                         |
|          **EXTENSION_STORES**           |                  `[]`                  | Any additional extension stores to use, the format is `["https://raw.githubusercontent.com/MY_ACCOUNT/MY_EXTENSION_STORE/tree/repo.min.json", "https://raw.githubusercontent.com/MY_ACCOUNT_2/MY_REPO_2/repo/index.pb"]` |
|       **MAX_SOURCES_IN_PARALLEL**       |                  `6`                   |          Range: 1 <= n <= 20 - Sets how many sources can do requests (updates, downloads) in parallel. Updates/Downloads are grouped by source and all mangas of a source are updated/downloaded synchronously           |
|           **UPDATE_INTERVAL**           |                  `12`                  |                          Time in hours - 0 to disable it - (doesn't have to be full hours e.g. 12.5) - range: 6 <= n < ∞ - Interval in which the global update will be automatically triggered                           |
|             **BACKUP_TIME**             |                `00:00`                 |                                                             Range: hour: 0-23, minute: 0-59 - Time of day at which the automated backup should be triggered                                                              |
|           **BACKUP_INTERVAL**           |                  `1`                   |                                                   Time in days - 0 to disable it - range: 1 <= n < ∞ - Interval in which the server will automatically create a backup                                                   |
|             **BACKUP_TTL**              |                  `14`                  |                                                   Time in days - 0 to disable it - range: 1 <= n < ∞ - How long backup files will be kept before they will get deleted                                                   |
|      **AUTO_BACKUP_INCLUDE_MANGA**      |                 `true`                 |                                                                                         If the auto-backup should include manga                                                                                          |
|   **AUTO_BACKUP_INCLUDE_CATEGORIES**    |                 `true`                 |                                                                                       If the auto-backup should include categories                                                                                       |
|    **AUTO_BACKUP_INCLUDE_CHAPTERS**     |                 `true`                 |                                                                                        If the auto-backup should include chapters                                                                                        |
|    **AUTO_BACKUP_INCLUDE_TRACKING**     |                 `true`                 |                                                                                        If the auto-backup should include tracking                                                                                        |
|     **AUTO_BACKUP_INCLUDE_HISTORY**     |                 `true`                 |                                                                                        If the auto-backup should include history                                                                                         |
|   **AUTO_BACKUP_INCLUDE_CLIENT_DATA**   |                 `true`                 |                                                                                      If the auto-backup should include client data                                                                                       |
| **AUTO_BACKUP_INCLUDE_SERVER_SETTINGS** |                 `true`                 |                                                                                    If the auto-backup should include server settings                                                                                     |
|        **FLARESOLVERR_ENABLED**         |                `false`                 |                                                                                   Whether FlareSolverr is enabled and available to use                                                                                   |
|          **FLARESOLVERR_URL**           |        `http://localhost:8191`         |                                                                                           The URL of the FlareSolverr instance                                                                                           |
|        **FLARESOLVERR_TIMEOUT**         |                  `60`                  |                                                                        Time in seconds for FlareSolverr to timeout if the challenge is not solved                                                                        |
|      **FLARESOLVERR_SESSION_NAME**      |               `suwayomi`               |                                                                             The name of the session that Suwayomi will use with FlareSolverr                                                                             |
|      **FLARESOLVERR_SESSION_TTL**       |                  `15`                  |                                                                                      The time to live for the FlareSolverr session                                                                                       |
|  **FLARESOLVERR_RESPONSE_AS_FALLBACK**  |                `false`                 |                                                                             Use the response from FlareSolverr if Suwayomi does not succeed                                                                              |
|            **DATABASE_TYPE**            |                  `H2`                  |                                                                                                   `H2` or `POSTGRESQL`                                                                                                   |
|            **DATABASE_URL**             | `postgresql://localhost:5432/suwayomi` |                                                                                  The URL of the database, only used for non-h2 database                                                                                  |
|          **DATABASE_USERNAME**          |                  ` `                   |                                                                                     Database username, only used for non-h2 database                                                                                     |
|          **DATABASE_PASSWORD**          |                  ` `                   |                                                                                     Database password, only used for non-h2 database                                                                                     |
|           **DATABASE_SCHEMA**           |               `suwayomi`               |                                                                                 The name of the database schema that is going to be used                                                                                 |
|     **USE_HIKARI_CONNECTION_POOL**      |                 `true`                 |                                                                                  Use Hikari Connection Pool to connect to the database.                                                                                  |
|        **HIKARI_MAX_POOL_SIZE**         |                 `true`                 |                                             The maximum number of actual connections to the database; see https://github.com/brettwooldridge/HikariCP/wiki/About-Pool-Sizing                                             |
|            **KCEF_ENABLED**             |                 `true`                 |                                                                                          Enable the WebView via CEF (Chromium).                                                                                          |


### Memory
To keep the server's memory from growing over time, the image sets `MALLOC_ARENA_MAX=2` and `JDK_JAVA_OPTIONS=-XX:TrimNativeHeapInterval=60000 -XX:G1PeriodicGCInterval=300000 -XX:MaxHeapFreeRatio=30 -XX:MinHeapFreeRatio=10`: the JVM gives freed native memory back to the system every minute, keeps at most 30% of its heap empty, and runs a garbage collection after 5 minutes without any so the heap shrinks back once the server is idle. Redefine either variable to change it. Other Java options, like a maximum heap size, can be passed with `JAVA_TOOL_OPTIONS`, for example `JAVA_TOOL_OPTIONS=-Xmx1g`.

### Supervisor: WebView on demand, sleep when idle
The container runs a small supervisor (`supervisor/`, about 10 MB) in front of the server. It listens on Suwayomi's port, proxies to the server on a loopback port, and saves memory in two ways:

- **WebView on demand.** The upstream image always starts Chromium (KCEF) and the Xvfb display it renders on, and preloads `libcef.so` into Java, whether or not anything uses a WebView. Here the server starts *slim*, without them. When a WebView is asked for (`/api/v1/webview`, or `POST /__supervisor/webview`), it is restarted with them, once the requests in flight are done. After `ENGINE_WEBVIEW_IDLE_MINUTES` with the WebView unused, it goes back to slim, unless sleep is on and due within that time anyway. Such a restart is not a request and does not postpone the sleep.
- **Sleep.** With `ENGINE_SLEEP=true`, the server is stopped after `ENGINE_IDLE_MINUTES` without a request, which leaves only the supervisor. The next request starts it again and waits for it. Stopping is a clean shutdown (SIGTERM), and Suwayomi's page cache (`/tmp/Tachidesk/manga-cache`) is emptied each time.

Measured with 9 extensions installed, after browsing, searching and reading through each:

| Setup | Resident memory |
|---|---|
| Slim, `-Xmx768m -XX:+UseSerialGC`, no other options | 516 MB |
| Slim, with the `ENGINE_JAVA_OPTS` defaults below | 447 MB |
| Slim, defaults plus `-XX:+UseG1GC -XX:ParallelGCThreads=2 -XX:ConcGCThreads=1` | 325 MB |
| Asleep | about 10 MB (the supervisor) |

Waking took 2.7 s on the test machine (9 extensions); a slower CPU takes longer. Every request waits for it.

|           Variable                |   Default   | Description |
|:---------------------------------:|:-----------:|:------------|
|      **ENGINE_SUPERVISOR**        |   `true`    | `false` starts the server directly, as upstream: with Chromium, unless `ENGINE_WEBVIEW=off` or `KCEF_ENABLED=false`. |
|        **ENGINE_WEBVIEW**         | `on-demand` | `off`: never start Chromium; extensions that need a WebView fail. `on-demand`: slim until a WebView is asked for. `always`: always with Chromium. |
|  **ENGINE_WEBVIEW_IDLE_MINUTES**  |    `10`     | In `on-demand` mode, how long the WebView may go unused before the server goes back to slim. |
|         **ENGINE_SLEEP**          |   `false`   | Stop the server when idle and start it on the next request. |
|      **ENGINE_IDLE_MINUTES**      |    `15`     | How long the server must go without a request before it sleeps. |
|       **ENGINE_JAVA_OPTS**        | `-XX:+UseCompactObjectHeaders -XX:TieredStopAtLevel=1 -XX:ReservedCodeCacheSize=64m` | Java options added to the command line. Set to empty to remove them. Choose the collector and heap with `JAVA_TOOL_OPTIONS`; a collector here would conflict with one there. |
|     **ENGINE_START_TIMEOUT**      |    `300`    | Seconds the server has to start answering before the start counts as failed. |
|      **ENGINE_STOP_TIMEOUT**      |    `30`     | Seconds the server has to exit before it is killed. |
|     **ENGINE_INTERNAL_PORT**      |   `4568`    | The loopback port the server listens on behind the supervisor. |
|        **ENGINE_LISTEN**          | `BIND_IP:BIND_PORT` | The address the supervisor listens on. The `HEALTHCHECK` asks the same address, or the loopback when it is every address. |

The image also sets `WEB_UI_ENABLED=false`, so Suwayomi's own web UI is off. Set `WEB_UI_ENABLED=true` to turn it back on.

**Request headers.** Clients can say how a request treats a sleeping server. The supervisor removes these headers before the request reaches Suwayomi:
- `X-Engine-Wake: 0`: do not start the server for this request. While it is not running, the request gets `503` with `X-Engine-State: asleep` (or `starting`, `stopping`, ...). Use this for background housekeeping.
- `X-Engine-Touch: 0`: this request does not postpone the next sleep. Use this for polling.
- `X-Engine-Reason: <text>`: why the server is woken, for the log.

Every answer carries `X-Engine-Supervisor: <version>`, and proxied answers carry `X-Engine-State: running`.

**Control API** (under `/__supervisor/`):

| Request | What it does |
|---|---|
| `GET health` | `200` unless the server keeps failing to start. Never wakes it. This is the container's `HEALTHCHECK`. |
| `GET state` | State, mode, memory (`serverBytes` for the JVM's process group, `containerBytes` for the cgroup), settings, last activity, when it will sleep. |
| `POST wake` | Starts the server and answers once it is up. A client calls this first, so its own request timeout does not have to cover a cold start. |
| `POST webview` | Same as `wake`, but with Chromium. |
| `GET` / `POST config` | Reads or changes `{"sleep": bool, "idleMinutes": n, "webview": "off\|on-demand\|always"}`, or `{"reset": true}`. Changes are saved in `supervisor.json` in the data volume and win over the environment until reset. |

`webview` and a `POST` to `config` need Suwayomi's own login, as Basic auth, whenever Suwayomi has authentication on.

> [!CAUTION]
> This docker image is known to occasionally fail to work. This seems to be caused by problems in the download. If the logs simply end with `LD_PRELOAD=/opt/catch_abort.so /home/suwayomi/.local/share/Tachidesk/bin/kcef/libcef.so`, please remove the downloaded image and pull again. If this does not help, open a [new issue](https://github.com/Suwayomi/Suwayomi-Server-docker/issues/new).


### Downloads Folder
We do not allow configuration of the downloads folder, since Docker Volumes can handle that instead, here is an example of a docker-compose.yaml that has downloads volume configuration:
```yaml
  suwayomi_server:
    image: ghcr.io/suwayomi/suwayomi-server:stable
    container_name: Suwayomi-Server
    volumes: # The order matters! Make sure the downloads is first in the volume list or it will not work!
      - /example/suwayomi-server/downloads:/home/suwayomi/.local/share/Tachidesk/downloads
      - /example/suwayomi-server/files:/home/suwayomi/.local/share/Tachidesk
    ports:
      - 4568:4567
    restart: unless-stopped
```

# Docker tags

## Latest

`ghcr.io/suwayomi/suwayomi-server:latest` 

The latest stable release of the server. Also tagged as `:stable`.

## Preview

`ghcr.io/suwayomi/suwayomi-server:preview`

The latest preview release of the server. Can be buggy!

# Credit

[Suwayomi-Server](https://github.com/Suwayomi/Suwayomi-Server) is licensed under `MPL v. 2.0`.

# License

    This Source Code Form is subject to the terms of the Mozilla Public
    License, v. 2.0. If a copy of the MPL was not distributed with this
    file, You can obtain one at http://mozilla.org/MPL/2.0/.
