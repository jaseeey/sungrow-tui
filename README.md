# Sungrow Manager

A terminal app for Sungrow hybrid inverters. It reads the inverter directly over your local network using Modbus TCP,
with no iSolarCloud account needed, and shows solar, home, battery and grid power. It only reads, unless you turn on
[battery control](#battery-control).

It is written for an SH15T with an SBH battery. Register numbers follow the community [SHx register
map](https://github.com/mkaiser/Sungrow-SHx-Inverter-Modbus-Home-Assistant) and solar, home, grid and battery discharge
readings have been checked against a real SH15T.

## Getting started

You need Go 1.24 or later, and Modbus TCP reachable on the inverter (port 502).

```bash
go build ./cmd/sungrowctl
./sungrowctl setup
./sungrowctl dash
```

`setup` asks for the inverter's address, or scans your network for it, and for a town for the [solar
forecast](#solar-forecast). It can be run again to change them, and keeps the rest of the config file. To try the
dashboard without it, use `dash --host 192.168.1.100`.

The scan asks each address on your private networks for a Sungrow serial number and changes nothing. When there is no
inverter on this computer's network, it looks for a router in each 192.168.x.0 network and scans those that have one. Of
a network with more than about 1,000 addresses, only the 256 around this computer are scanned. You can also type a
network to scan as the address, such as 192.168.1.0/24. The scan needs `--port` or `--unit` when those are not 502 and
1. Reserve the inverter's address in your router, or it may change later.

## Commands

| Command | Purpose |
|---|---|
| `setup` | Find the inverter and set the forecast's town. |
| `dash` | Full-screen dashboard with an animated power flow and today's totals. |
| `metrics` | One reading as JSON. |
| `watch` | A reading every interval, as JSON lines or a table with `-o table`. |
| `ping` | The inverter's serial number. |
| `limit get` | The export limit and whether it is enabled. |
| `probe` | Raw register values, for example `probe --type input --start 5011 --count 8`. |

In the dashboard, `a` pauses the animation, `d` switches between the flow and the string, battery and inverter details,
`r` refreshes and `q` quits. The flow needs a terminal of at least 77×23 and grows with the window; smaller ones
show a list instead. Windows of 35 rows or more also show a rolling graph of the last 10 minutes,
or of the last 60 readings when the interval is longer than 10 seconds. It is not saved when you quit.

In larger windows each box also has a picture. The battery's fills to its level, and the sun twinkles while there is
solar power.

Each arrow has the colour of the source it stands for. The inverter only reports totals, so this is an estimate: solar
serves the home first, then the battery, then the grid, and the battery serves the home before the grid.

The dashboard also helps with deciding what to switch on or off:

- **Spare solar** is the solar power the home is not using, so it is being exported or charging the battery. The bar is
  its share of the solar power. If an export limit is holding the panels back, there is more than it shows.
- **The grid box turns red** when at least 200 W has come from the grid for 30 seconds. Charging the battery from the
  grid does not count.
- **The battery box shows how long the battery will last** at its average use over the last 2 minutes. It turns yellow
  when that is before the morning, except between the morning and midday, when solar may still make up for it. The
  estimate uses the battery size, minimum level and backup reserve set in the inverter, and is left out when they cannot
  be read. It is also left out while the battery is told to charge or discharge, but only `--control` can tell.

Today's home use is worked out from the solar, battery and grid counters, so it includes conversion losses. Home power is
the inverter's own reading and does not. The loss is shown separately in the details view, and in the inverter box in
larger windows. It is worked out as solar plus battery power minus the inverter's output.

Grid power is positive when importing and battery power is positive when discharging. Values that could not be read show
as `—`, or `null` in JSON.

## Solar forecast

Set a location to see how much solar energy to expect today and tomorrow. It is off by default. `sungrowctl setup` lists
the towns to choose from and saves the position of yours, or you can add it to the config file:

```yaml
forecast:
  location: Springfield, Illinois # a town with its state or country, or a latitude and longitude such as 39.8, -89.6
```

The estimate compares what the panels have made with the sunlight there was, over up to 14 days, and applies that to the
forecast. It needs no panel sizes, works after a few hours of sun and improves as the dashboard is used on more days.
What the home uses in a day is only learned when the dashboard is open after 8 pm, so there is no warning before then.
Days when an export limit held the panels back make it read low. The box turns yellow when the solar expected tomorrow,
or today before the morning, is less than the home uses in a day, so the battery may not be refilled. It appears when
the window has room to the right of the solar box, and the details view always shows it.

The weather comes from [Open-Meteo](https://open-meteo.com/) (CC BY 4.0), which is free for non-commercial use. A town's
name is sent to it once to find its position. After that the position, rounded to about 10 km, is sent about once an hour.

`setup` can also guess the town from your internet connection, if you ask it to. That shows your internet address to
[GeoJS](https://www.geojs.io/), and can be well off, especially with a VPN.

## Battery control

`dash --control` adds keys to charge or discharge the battery at a set power for a set time:

| Key | Action |
|---|---|
| `c` / `x` | Set up a charge or discharge. Arrow keys change the power and duration, `enter` then `y` starts it. |
| `s` | Stop, and return to self-consumption. |

The power is the battery's, not the grid's: discharging at 5 kW while the home uses 2 kW exports about 3 kW. The
inverter's own battery level, power and export limits still apply.

The dashboard has to stay open, as the inverter has no timer. Quitting stops the session first. If the app or connection
is lost, the inverter should return to self-consumption within a minute, using the timeout of its external EMS mode.

Reopening the dashboard with `--control` within that minute carries on with the same end time. A session that something
else started is shown too, and can be stopped after confirming.

Discharging, and the return to self-consumption when the app goes quiet, have been checked on a real SH15T. Charging has
only been tested against a simulated inverter. Sungrow's protocol says settings cannot be written often through its
WiNet-S, WiNet-S2 and Logger1000 modules, and this writes one every 20 seconds, so the inverter's own LAN port is the
better choice.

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
| | `SUNGROW_MORNING` | `dashboard.morning` | `07:00` |
| | `SUNGROW_IMPORT_ALERT_W` | `dashboard.import_alert_w` | `200` |
| | `SUNGROW_LOCATION` | `forecast.location` | off |

The config file is `~/.config/sungrow-manager/config.yaml`, or under `$XDG_CONFIG_HOME` when that is set:

```yaml
host: 192.168.1.100
interval: 5s
dashboard:
  morning: 06:30 # when solar takes over again
  import_alert_w: 500
```

## Development

```bash
go vet ./... && go test -race ./...
```

Only `internal/control` writes to the inverter.
