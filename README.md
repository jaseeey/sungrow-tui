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

`setup` asks whether you use a [daemon](#daemon), for the inverter's address, or scans your network for it, and for a
town for the [solar forecast](#solar-forecast). It can be run again to change them, and keeps the rest of the config
file. To try the dashboard without it, use `dash --host 192.168.1.100`.

The scan asks each address on your private networks for a Sungrow serial number and changes nothing. When there is no
inverter on this computer's network, it looks for a router in each 192.168.x.0 network and scans those that have one. Of
a network with more than about 1,000 addresses, only the 256 around this computer are scanned. You can also type a
network to scan as the address, such as 192.168.1.0/24. The scan needs `--port` or `--unit` when those are not 502 and
1. Reserve the inverter's address in your router, or it may change later.

## Commands

| Command | Purpose |
|---|---|
| `setup` | Find the inverter or a daemon, and set the forecast's town and the size of the panels. |
| `dash` | Full-screen dashboard with an animated power flow and today's totals. |
| `serve` | The [daemon](#daemon), which records the inverter for dashboards to use. |
| `metrics` | One reading as JSON. |
| `watch` | A reading every interval, as JSON lines or a table with `-o table`. |
| `ping` | The inverter's serial number. |
| `limit get` | The export limit and whether it is enabled. |
| `probe` | Raw register values, for example `probe --type input --start 5011 --count 8`. |

In the dashboard, `a` pauses the animation, `d` switches between the flow and the string, battery and inverter details,
`r` refreshes and `q` quits. The flow needs a terminal of at least 77×23 and grows with the window; smaller ones show a
list instead. Windows of 35 rows or more also show a rolling graph of the last 10 minutes, or of the last 60 readings
when the interval is longer than 10 seconds. It is not saved when you quit, unless you use a [daemon](#daemon).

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
  when that is before solar can run the home again, unless solar can still make up for it today. The estimate uses the
  battery size, minimum level and backup reserve set in the inverter, and is left out when they cannot be read. It is
  also left out while the battery is told to charge or discharge, but only `--control` can tell.

Larger windows also show how much of its size the inverter uses and how warm it is, and the temperature and health of
the battery. The details view has these too, with the grid's frequency. They are read every 30 seconds, apart from the
battery's, and left out when the inverter does not report them.

Today's home use is worked out from the solar, battery and grid counters, so it includes conversion losses. Home power
is the inverter's own reading and does not. The loss is shown separately in the details view, and in the inverter box in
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
forecast. It does not use the panel sizes, works after a few hours of sun and improves as the dashboard is used on more
days. Without a [daemon](#daemon), what the home uses in a day is only learned when the dashboard is open after 8 pm, so
there is no warning before then. Days when an export limit held the panels back make it read low. The box turns yellow
when the solar expected tomorrow, or today before solar takes over, is less than the home uses in a day, so the battery
may not be refilled. It appears when the window has room to the right of the solar box, and the details view always
shows it.

The dashboard also follows the sun at that location. From the forecast for each hour it works out when solar should
start to run the home again, which is later on a dark morning, and the battery warning uses that time. On a day too dark
for that it uses the brightest part of the day. Until it has learned what the panels make and the home uses, it assumes
an hour after sunrise. In the afternoon it compares what the panels really make with what the home uses, averaged over
about half an hour so that a passing cloud does not count as sunset. The solar box shows when solar is ramping up or
down, and when the sun rises. Without a location the battery has to last until 07:00, or until `dashboard.morning` when
that is set.

The forecast and the current weather are updated every 15 minutes. The weather shown for a day is what most of its
daylight is like, with the hours around noon counting the most. Rain is shown when it takes up about a quarter of that
or more.

### Panel efficiency

With the size of your panels, the solar box in larger windows shows how much of it they make, such as 38% of 10 kW.
The details view shows that too, and how well they are doing: what they make, as a percentage of what their size should
give in the sunlight there is. `sungrowctl setup` asks for it when there is a location, or you can add each group of
panels that faces the same way to the config file:

```yaml
panels:
  - kw: 6.6
    tilt: 22.5 # degrees, where 0 is flat
    direction: 0 # degrees on a compass, where 0 is north and 90 is east
  - kw: 3.3
    tilt: 22.5
    direction: 270
```

Panels are rated at 25 °C in full sun, so 75 to 90% is normal, and less on a hot day. The sunlight is an estimate by the
weather service for each hour, so the percentage jumps when clouds pass and can go above 100%. The details view also
compares the whole day so far, which is better for spotting dirt, shade or a fault. It is left out when there is little
sun.

When your panels face every way, enter their total size and press Enter at the question about their direction. They then
count as flat, with a `tilt` of 0, as they get about the same sunlight together, or some 5% less on a typical roof.

When the inverter has nowhere to send more power, because of an export limit or its own size, the solar box says that
the panels are held back. The percentage for the day still includes that time, so it reads low.

With a [daemon](#daemon), the panels belong in the daemon's config file.

### Where the weather comes from

The weather comes from [Open-Meteo](https://open-meteo.com/) (CC BY 4.0), which is free for non-commercial use. A town's
name is sent to it once to find its position. After that the position, rounded to about 10 km, is sent about every 15
minutes while the dashboard is open, or around the clock when you run a [daemon](#daemon). With panels set, their tilt
and direction are sent too.

`setup` can also guess the town from your internet connection, if you ask it to. That shows your internet address to
[GeoJS](https://www.geojs.io/), and can be well off, especially with a VPN.

## Daemon

A daemon reads the inverter around the clock on a computer that is always on, such as a home server. It is optional, and
only reads. With one:

- The dashboard's graph starts with what happened before you opened it, and `g` switches it between the last 10 minutes,
  hour, day and week.
- Any number of dashboards can be open, as only the daemon connects to the inverter.
- The forecast learns from the whole day instead of only while a dashboard is open.

Run `sungrowctl setup` on the server and answer `y` to running the daemon on this computer. It creates a password and
shows it. Then start it:

```bash
sungrowctl serve
```

Run `setup` on your other computers and enter the server's address and that password. `dash` then goes through the
daemon, and says so in its title. When the daemon cannot be reached the dashboard says that too, and does not switch to
the inverter by itself. `dash --direct` connects straight to the inverter, and so do `--host` and `--control`. On a
computer that uses a daemon elsewhere, `setup` does not ask for the inverter's address, so add `--host` to these.

The daemon has to read at least once a minute, so `serve` refuses a longer `interval`.

To keep the daemon running on a Linux server with systemd 250 or later, use the
[service file](docs/sungrow-manager.service):

```bash
sudo install sungrowctl /usr/local/bin/
sudo sungrowctl setup --config /etc/sungrow-manager/config.yaml
sudo install -m 644 docs/sungrow-manager.service /etc/systemd/system/
sudo systemctl enable --now sungrow-manager
```

That config file belongs to root. To open the dashboard on the server, run `sungrowctl setup` as yourself, answer `n` to
running the daemon and enter `localhost` with the password.

Its messages are in `journalctl -u sungrow-manager`, and its recordings in `/var/lib/sungrow-manager`. Without the
service file they are in `~/.local/state/sungrow-manager`. Averages over five minutes are kept for good as JSON lines,
with a file for each month, which takes about 30 MB a year.

### What it learns

From the last four weeks, the daemon works out:

- what the home uses at each hour, with weekdays and weekends apart, and how much more it uses in hot and cold weather
- what the panels make of the sunlight at each hour, which covers shade and the way the roof faces
- how far its forecasts for the next day were off, for each kind of weather, and corrects the next ones for that

The solar estimate starts after a few hours of sun and the home's use after the first full day. Both get better over the
first weeks, and the correction needs several evenings with a forecast. Until then the dashboard says that it is
learning.

### Access

The password keeps other devices on your network from reading your energy data. It is sent unencrypted, so use the
daemon on a network you trust or through a VPN, and do not open its port to the internet. The config file holds the
password, so `setup` makes it readable only by you.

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
| | `SUNGROW_MORNING` | `dashboard.morning` | follows the sun |
| | `SUNGROW_IMPORT_ALERT_W` | `dashboard.import_alert_w` | `200` |
| | `SUNGROW_LOCATION` | `forecast.location` | off |
| | | `panels` | none, see [Panel efficiency](#panel-efficiency) |
| | `SUNGROW_DAEMON` | `daemon.address` | off |
| | `SUNGROW_DAEMON_PASSWORD` | `daemon.password` | required by `serve` |
| | `SUNGROW_DAEMON_LISTEN` | `daemon.listen` | `:8765` |
| | `SUNGROW_DAEMON_DATA` | `daemon.data` | see [Daemon](#daemon) |

The config file is `~/.config/sungrow-manager/config.yaml`, or under `$XDG_CONFIG_HOME` when that is set:

```yaml
host: 192.168.1.100
interval: 5s
dashboard:
  morning: 06:30 # when solar takes over again, instead of following the sun
  import_alert_w: 500
```

## Development

```bash
go vet ./... && go test -race ./...
```

Only `internal/control` writes to the inverter.
