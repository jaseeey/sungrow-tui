# Sungrow Manager

A read-only terminal app for Sungrow hybrid inverters. It reads the inverter directly over your local network using
Modbus TCP, with no iSolarCloud account needed, and shows solar, home, battery and grid power.

It is written for an SH15T with an SBH battery. Register numbers follow the community
[SHx register map](https://github.com/mkaiser/Sungrow-SHx-Inverter-Modbus-Home-Assistant) and have so far only been
tested against a simulated inverter.

## Getting started

You need Go 1.24 or later, and Modbus TCP reachable on the inverter (port 502).

```bash
go build ./cmd/sungrowctl
./sungrowctl dash --host 192.168.1.100
```

## Commands

| Command | Purpose |
|---|---|
| `dash` | Full-screen dashboard. `r` refreshes, `q` quits. |
| `metrics` | One reading as JSON. |
| `watch` | A reading every interval, as JSON lines or a table with `-o table`. |
| `ping` | The inverter's serial number. |
| `limit get` | The export limit and whether it is enabled. |
| `probe` | Raw register values, for example `probe --type input --start 5011 --count 8`. |

Grid power is positive when importing and battery power is positive when discharging. Values that could not be read show
as `—`, or `null` in JSON.

## Configuration

Flags override environment variables, which override the config file.

| Flag | Environment variable | Config key | Default |
|---|---|---|---|
| `--host` | `SUNGROW_HOST` | `host` | required |
| `--port` | `SUNGROW_PORT` | `port` | `502` |
| `--unit` | `SUNGROW_UNIT` | `unit` | `1` |
| `--interval` | `SUNGROW_INTERVAL` | `interval` | `2s` |
| `--timeout` | `SUNGROW_TIMEOUT` | `timeout` | `5s` |
| `-o` | `SUNGROW_OUTPUT` | `output` | `json` |

The config file is `~/.config/sungrow-manager/config.yaml`, or under `$XDG_CONFIG_HOME` when that is set:

```yaml
host: 192.168.1.100
interval: 5s
```

## Development

```bash
go vet ./... && go test -race ./...
```

The app never writes to the inverter.
