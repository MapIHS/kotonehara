#!/bin/sh
# Checks that Heroku lets the bot finish its work before it stops the image:
# image-stop-test.sh <image>
set -eu
docker=${DOCKER:-docker}
image=$1
name=kotonehara-stop-test
bot=$(mktemp)
trap '"$docker" rm --force "$name" >/dev/null 2>&1 || true; rm -f "$bot"' EXIT

# Stands in for the bot, which would need WhatsApp and a database.
cat > "$bot" <<'BOT'
#!/bin/sh
trap 'sleep 1; echo finished; exit 0' TERM
echo started
while :; do sleep 0.1; done
BOT
chmod 755 "$bot"

# Without an entry point, Heroku lets a shell run the command.
if [ "$("$docker" image inspect --format '{{len .Config.Entrypoint}}' "$image")" = 0 ]; then
  set -- --entrypoint /bin/sh "$image" -c "$("$docker" image inspect --format '{{join .Config.Cmd " "}}' "$image")"
fi
"$docker" create --init --name "$name" --network none "$@" >/dev/null
"$docker" cp "$bot" "$name:/app/hara"
"$docker" start "$name" >/dev/null
for _ in $(seq 50); do
  "$docker" logs "$name" 2>&1 | grep -q started && break
  sleep 0.1
done

# Heroku stops all processes at once.
"$docker" exec "$name" sh -c 'kill -TERM -1' || true
code=$(timeout 30 "$docker" wait "$name")
if [ "$code" != 0 ] || ! "$docker" logs "$name" 2>&1 | grep -qx finished; then
  "$docker" logs "$name"
  echo "The bot was cut off with status $code."
  exit 1
fi
echo "The bot could finish its work."
