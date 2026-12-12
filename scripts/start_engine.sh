#!/bin/sh

# Starts the Suwayomi JVM. startup_script.sh has written server.conf by now.
#
# ENGINE_MODE:
#   slim     no Chromium (KCEF), no Xvfb: what the server needs for extensions, at a fraction of the memory
#   webview  with Chromium and the Xvfb display it renders on, as the upstream image always runs
#   legacy   without the supervisor (ENGINE_SUPERVISOR=false): webview, unless ENGINE_WEBVIEW=off or
#            KCEF_ENABLED=false asks for slim
# Under the supervisor (ENGINE_MODE slim or webview) the server listens on 127.0.0.1:ENGINE_INTERNAL_PORT and the
# supervisor answers on Suwayomi's own port in front of it.

set -e

DATA=/home/suwayomi/.local/share/Tachidesk
MODE="${ENGINE_MODE:-legacy}"
SUPERVISED=true

if [ "$MODE" = "legacy" ]; then
  SUPERVISED=false
  if [ "${ENGINE_WEBVIEW}" = "off" ] || [ "${KCEF_ENABLED}" = "false" ]; then
    MODE=slim
  else
    MODE=webview
  fi
fi

if [ "$MODE" = "webview" ] && ! command -v Xvfb >/dev/null; then
  echo "Suwayomi built without KCEF support, starting without a WebView"
  MODE=slim
fi

# Fewer, cheaper JIT and object headers; ENGINE_JAVA_OPTS="" turns them off. Heap and collector come from
# JAVA_TOOL_OPTIONS (set by the compose file) or the JVM's defaults.
ENGINE_JAVA_OPTS="${ENGINE_JAVA_OPTS--XX:+UseCompactObjectHeaders -XX:TieredStopAtLevel=1 -XX:ReservedCodeCacheSize=64m}"

set --
if [ "$SUPERVISED" = "true" ]; then
  set -- "$@" -Dsuwayomi.tachidesk.config.server.ip=127.0.0.1 \
    "-Dsuwayomi.tachidesk.config.server.port=${ENGINE_INTERNAL_PORT:-4568}"
fi

rm -rf "$DATA"/cache/kcef/Singleton*
unset LD_PRELOAD

if [ "$MODE" = "webview" ]; then
  # Xvfb is started here and java exec'd below, instead of going through xvfb-run, so that java receives the stop
  # signal itself and can shut down (close the database, ...). Under the supervisor both share a process group,
  # which the supervisor kills once java has exited.
  # -displayfd picks a free display, like xvfb-run's --auto-servernum, and writes it once Xvfb accepts connections.
  display_file="$(mktemp)"
  Xvfb -displayfd 3 -screen 0 1280x1024x24 -nolisten tcp 3>"$display_file" >/dev/null 2>&1 &
  tries=0
  while [ ! -s "$display_file" ] && [ "$tries" -lt 100 ]; do
    sleep 0.1
    tries=$((tries + 1))
  done
  if [ -s "$display_file" ]; then
    export DISPLAY=":$(cat "$display_file")"
  else
    echo "Xvfb did not start, the WebView will not work"
  fi
  rm -f "$display_file"

  if [ -d /opt/kcef/jcef ]; then
    # if we have KCEF downloaded in the container, attempt to link it into the data directory where Suwayomi expects it
    if [ ! -d "$DATA/bin" ]; then
      mkdir -p "$DATA/bin"
    fi
    if [ ! -d "$DATA/bin/kcef" ] && [ ! -L "$DATA/bin/kcef" ]; then
      rm -rf "$DATA/bin/kcef"
      ln -s /opt/kcef/jcef "$DATA/bin/kcef"
    fi
  fi
  if [ -d "$DATA/bin/kcef" ] || [ -L "$DATA/bin/kcef" ]; then
    # make sure all files are always executable. KCEF (and our downloader) ensure this on creation, but if the flag is lost
    # at some point, CEF will die
    chmod -R a+x "$DATA/bin/kcef" 2>/dev/null || true
  fi
  export LD_PRELOAD="$DATA/bin/kcef/libcef.so"
  # Without the supervisor, server.conf's kcefEnabled (KCEF_ENABLED) decides, as before.
  if [ "$SUPERVISED" = "true" ]; then
    set -- "$@" -Dsuwayomi.tachidesk.config.server.kcefEnabled=true
  fi
else
  # No display and no Chromium: libcef.so is not preloaded (it alone maps well over 100 MB into the JVM) and the
  # server is told not to start CEF, which it otherwise does at boot whether or not anything uses it.
  set -- "$@" -Djava.awt.headless=true -Dsuwayomi.tachidesk.config.server.kcefEnabled=false
fi

if [ -f /opt/catch_abort.so ]; then
  export LD_PRELOAD="/opt/catch_abort.so${LD_PRELOAD:+ $LD_PRELOAD}"
fi
echo "Starting Suwayomi ($MODE mode) LD_PRELOAD=${LD_PRELOAD:-}"
export DBUS_SESSION_BUS_ADDRESS="disabled:"
# shellcheck disable=SC2086 # ENGINE_JAVA_OPTS is a list of options
exec java $ENGINE_JAVA_OPTS "$@" -Duser.home=/home/suwayomi -jar "/home/suwayomi/startup/tachidesk_latest.jar"
