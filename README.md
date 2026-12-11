# kiosksync

Declarative, idempotent CLI tool to manage [Kiosk Satellite](https://github.com/jxlarrea/kiosk-satellite) tablet settings over the Remote Administration REST API (`:2324`).

## Usage

```sh
# Dry-run drift check (default)
kiosksync --config /etc/kiosksync/config.yaml --env-file /etc/gofig/secrets/kiosk.env --diff

# Apply drifted settings
kiosksync -u --config /etc/kiosksync/config.yaml --env-file /etc/gofig/secrets/kiosk.env

# Target a single tablet, inspect non-default drift, or export live settings
kiosksync --tablet KitchenRefrigerator1 --diff
kiosksync export --tablet KitchenRefrigerator1 --non-default --unmanaged --yaml
```

## Configuration

`kiosksync` loads YAML or JSON via `--config` (default `/etc/kiosksync/config.yaml`) and passwords from `--env-file` (default `/etc/gofig/secrets/kiosk.env`) or environment variables (`KIOSK_PASSWORD`, `KIOSK_PASSWORD_<TABLET>`, or a tablet's `password_env`).

```yaml
port: 2324
timeout_seconds: 10
shared:
  ha.url: https://homeassistant.dowhaus.com
  voice.ha_pipeline: Jarvis fast local
  voice.wake_arbitration: true
  voice.wake_arbitration_window_ms: 400
  voice.wake_word_sensitivity: slightly
tablets:
  - name: KitchenRefrigerator1
    host: 192.168.80.146
    settings:
      device.name: KitchenRefrigerator1
```

## Development

```sh
go test -race -cover ./...
go vet ./...
```

## License

BSD 2-Clause. See [LICENSE](LICENSE).
