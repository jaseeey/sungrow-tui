# sungrow-tui

A terminal dashboard for Sungrow hybrid inverters. It reads the inverter directly over your local network, so it needs
no iSolarCloud account and updates every 2 seconds.

- Live solar, home, battery and grid power, with today's totals and a graph.
- Hints for deciding what to switch on: spare solar, how long the battery will last, and a warning when you draw from
  the grid.
- An optional [solar forecast](#solar-forecast) for today and tomorrow.
- An optional [daemon](#daemon) that records around the clock.
- Optional [battery control](#battery-control). Without it, the app only reads.

This is an independent project, not made or supported by Sungrow.

## Contents

- [What you need](#what-you-need)
- [Install](#install)
- [First run](#first-run)
- [When something does not work](#when-something-does-not-work)
- [Update or remove](#update-or-remove)
- [Commands](#commands)
- [Dashboard](#dashboard)
- [Solar forecast](#solar-forecast)
- [Daemon](#daemon)
- [Battery control](#battery-control)
- [Configuration](#configuration)
- [Privacy](#privacy)
- [Development](#development)
- [Licence](#licence)

## What you need

- **A Sungrow hybrid inverter on your network, with Modbus TCP reachable on port 502.** The app is written for an SH15T
  with an SBH battery, and its readings have been checked against one. Other SH models share many of the same registers
  but have not been tested.
- **Linux.** There is also a download for macOS, and it builds for Windows, but neither has been tested.

## Install

### Download

Download the file for your computer from the [latest
release](https://github.com/jaseeey/sungrow-tui/releases/latest):

| Computer | File |
|---|---|
| Linux PC or server | `sungrow-tui-linux-amd64.tar.gz` |
| Raspberry Pi or other ARM computer, 64-bit | `sungrow-tui-linux-arm64.tar.gz` |
| Raspberry Pi, 32-bit | `sungrow-tui-linux-arm.tar.gz` |
| Mac with Apple silicon | `sungrow-tui-darwin-arm64.tar.gz` |
| Mac with an Intel processor | `sungrow-tui-darwin-amd64.tar.gz` |

`uname -m` tells you which: `x86_64` is amd64, `aarch64` is arm64, and `armv6l` or `armv7l` is arm. Then, in the
folder you downloaded it to, unpack it and install the program. For a Linux PC:

```bash
tar -xzf sungrow-tui-linux-amd64.tar.gz
cd sungrow-tui
sudo mkdir -p /usr/local/bin
sudo install sungrowctl /usr/local/bin/
```

The program is not signed by Apple, so macOS may refuse to open it. If it does, allow it under Privacy & Security in
System Settings. Safari may also have changed the file's name to end in `.tar`; if so, use that name.

### Build from source

This needs [Go](https://go.dev/dl/) 1.24 or later and Git:

```bash
git clone https://github.com/jaseeey/sungrow-tui.git
cd sungrow-tui
go build ./cmd/sungrowctl
```

This makes a single program, `sungrowctl`, in that folder. To run it from anywhere on Linux or macOS, install it:

```bash
sudo install sungrowctl /usr/local/bin/
```

Without that step, type `./sungrowctl` in the folder wherever this page says `sungrowctl`.

## First run

```bash
sungrowctl setup
sungrowctl dash
```

`setup` asks a few questions, and Enter is a good answer to most of them:

1. Whether you use a [daemon](#daemon). You do not need one to start.
2. Your inverter's address. Leave it empty to scan your network for it.
3. Your town, for the [solar forecast](#solar-forecast). You can skip it.
4. The size of your solar panels, when you gave a town. You can skip this too.

Run it again whenever you want to change something. Reserve the inverter's address in your router, or it may change
later.

In the dashboard, `d` shows the details and `q` quits. [More about the dashboard](#dashboard).

To try it without running `setup`, give the address yourself:

```bash
sungrowctl dash --host 192.168.1.100
```

## When something does not work

| Problem | What to try |
|---|---|
| The scan finds nothing | Look up the inverter's address in your router and enter that, or enter the network to scan, such as `192.168.1.0/24`. Add `--port` or `--unit` when yours are not 502 and 1. |
| `cannot connect to inverter` | Check the address with `sungrowctl ping --host 192.168.1.100`, which shows the serial number. Modbus TCP may be turned off, or a firewall may be in the way. |
| Readings drop out now and then | Other programs, such as Home Assistant, may be connected too. With several dashboards, use a [daemon](#daemon), which needs only one connection. |
| Some figures show `—` | The inverter did not report them, which other models may not. |
| A list instead of the power flow | Make the window at least 77×23. |

The scan only looks for a Sungrow serial number and changes nothing. On a network with more than about 1,000 addresses,
it covers the 256 around this computer.

## Update or remove

This replaces the program with the latest release, after comparing the download with its published checksum:

```bash
sudo sungrowctl update
```

Leave out `sudo` when the program is in a folder of your own. `sungrowctl update --check` only tells you whether there
is a newer release. Version 0.1.0 cannot update itself yet, so [download](#download) the next one by hand.

Then restart the dashboard and any daemon. A daemon has to be updated on its own computer, and the details in the
dashboard (`d`) show when its version differs from yours. With the [service file](#keeping-it-running), run this there:

```bash
sudo sungrowctl update && sudo systemctl restart sungrow-tui
```

If you built the program from source, run this in the folder you cloned instead, and install it again if you did before:

```bash
git pull && go build ./cmd/sungrowctl
```

To remove it, delete the folder you unpacked or cloned, `/usr/local/bin/sungrowctl`, the settings in
`~/.config/sungrow-tui` and, on Linux, what the forecast learned in `~/.cache/sungrow-tui`. If you ran a daemon, see
[where its recordings are](#keeping-it-running).

## Commands

| Command | Purpose |
|---|---|
| `setup` | Find the inverter or a daemon, and set the forecast's town and the size of the panels. |
| `dash` | The [dashboard](#dashboard). |
| `serve` | The [daemon](#daemon), which records the inverter for dashboards to use. |
| `metrics` | One reading as JSON. |
| `watch` | A reading every interval, as JSON lines or a table with `-o table`. |
| `ping` | The inverter's serial number. |
| `limit get` | The export limit and whether it is enabled. |
| `probe` | Raw register values, for example `probe --type input --start 5011 --count 8`. |
| `version` | The version of this program. |
| `update` | [Replace this program](#update-or-remove) with the latest release. |

Add `-h` to a command to see its options.

## Dashboard

`sungrowctl dash` opens it. These keys work in it:

| Key | Action |
|---|---|
| `d` | Switch between the power flow and the details of the strings, battery and inverter. |
| `g` | Change how far back the graph goes. Needs a [daemon](#daemon). |
| `v`, or click a box or a name above the graph | Switch the graph between solar and home, the battery, the grid, and all of them. |
| Click or drag on the graph | Show the figures at that moment. |
| `←` `→` | Do the same from the keyboard, moving one step at a time. |
| `Esc` | Clear the marker on the graph. |
| `a` | Pause the animation. |
| `r` | Refresh now. |
| `q` | Quit. |

With `--control` there are [more keys](#battery-control) to charge and discharge the battery.

The power flow needs a terminal of at least 77×23; smaller ones show a list. Larger windows add a graph of the last 10
minutes (from 35 rows), pictures, and the load, temperature and battery health.

The figures at a moment are what the graph shows there. For the last day and week they are averages over the few minutes
or longer given beside the graph's name. In a narrow window, a negative figure means charging or exporting. With a
[town set](#solar-forecast), the temperature and sky at that moment are shown too. They are for the area, not measured at
your home. To select text with the mouse, most terminals need Shift held down, or Option on a Mac.

### What the figures mean

- **Arrows** have the colour of the source they stand for. The inverter only reports totals, so this is an estimate:
  solar serves the home first, then the battery, then the grid.
- **On the graph**, what the home uses is in front of solar, so what shows above it is spare. The view of everything also
  stacks battery and grid power on top of solar. Below zero is charging and exporting.
- **Spare solar** is what the home is not using, so it is being exported or charging the battery. There may be more when
  an export limit holds the panels back.
- **The grid box turns red** when at least 200 W has come from the grid for 30 seconds, unless it charges the battery.
- **The battery box shows how long the battery will last** at its average use over the last 2 minutes. It turns yellow
  when that is before solar can run the home again.
- **Today's home use** includes conversion losses, and the home's power does not. The inverter's loss is shown
  separately.
- **Signs**: grid power is positive when importing and battery power when discharging. A value that could not be read is
  `—`, or `null` in JSON.

## Solar forecast

Set a location to see how much solar energy to expect today and tomorrow. It is off by default. `sungrowctl setup` lists
the towns to choose from and saves the position of yours, or you can add it to the [config file](#configuration):

```yaml
forecast:
  location: Springfield, Illinois # a town with its state or country, or a latitude and longitude such as 39.8, -89.6
```

The estimate compares what your panels have made with the sunlight there was, so it needs a few hours of sun first and
improves over the following days. The forecast box turns yellow when the solar expected is less than the home uses in a
day. Without a [daemon](#daemon), what the home uses is only learned while the dashboard is open after 8 pm.

The dashboard also uses the forecast to work out when solar will run the home again. Without a location it assumes
07:00, or `dashboard.morning` when that is set. The weather is updated every 15 minutes.

### When to ease off

In the afternoon and evening, the bar above today's totals says how long heavy use can go on, such as an air
conditioner. That is at least 1.5 kW more than the home usually uses in the evening:

```
Ease off by 18:00 for a full battery, by 20:50 to last the night
```

After the first time, the battery may not be full again by the end of the day. After the second, it may run out before
solar returns. Both go by the home's average use over the last 10 minutes, the forecast, and what the home usually uses
in the evening, so they move when those do. They count on only 70% of the solar that is forecast for the rest of the
day, so they tend to come a little early. Heavy clouds or a long dinner can still prove them wrong, and they come much
too early while an export limit holds the panels back.

They need a battery, a location, and some days to learn. A [daemon](#daemon) makes them much better, as it learns what
the panels and the home do at each hour.

### When the battery is full

While solar charges the battery, its box says when it should be full, such as `full by 10:20`, or how far it gets, such
as `reaches 88% today`. This goes by the same forecast and by what the home uses now, or in the morning by what it
usually uses when that is more. While the battery charges from the grid, it goes by how fast that is. It allows for
charging slowing down above 95%, as measured on one Sungrow SBH battery.

### Panel efficiency

With the size of your panels, the dashboard shows how much of it they make, such as 38% of 10 kW. The details view also
compares what they make with what they should give in the sunlight there is. `setup` asks for the size, or you can add
each group of panels that faces the same way to the config file, which is the daemon's when you run one:

```yaml
panels:
  - kw: 6.6
    tilt: 22.5 # degrees, where 0 is flat
    direction: 0 # degrees on a compass, where 0 is north and 90 is east
  - kw: 3.3
    tilt: 22.5
    direction: 270
```

75 to 90% is normal, and less on a hot day. The sunlight is an estimate, so the percentage jumps when clouds pass; the
one for the whole day is better for spotting dirt, shade or a fault. It reads low when an export limit or the inverter's
size holds the panels back.

When your panels face every way, enter their total size and press Enter at the question about their direction.

### Where the weather comes from

The weather comes from [Open-Meteo](https://open-meteo.com/) (CC BY 4.0), which is free for non-commercial use. It is
sent your town's name once. After that it gets your position, rounded to about 10 km, and the tilt and direction of any
panels, every 15 minutes while the dashboard or daemon runs.

`setup` can also guess your town, if you ask it to. That shows your internet address to [GeoJS](https://www.geojs.io/).

## Daemon

A daemon reads the inverter around the clock on a computer that is always on, such as a home server. It is optional, and
only reads. With one, the graph can also show the last hour, day and week, several dashboards can be open at once, and
the forecast learns from the whole day.

Run `sungrowctl setup` on the server and answer `y` to running the daemon on this computer. It creates a password and
shows it. Then start it:

```bash
sungrowctl serve
```

Run `setup` on your other computers and enter the server's address and that password. `dash` then goes through the
daemon. To connect straight to the inverter instead, use `dash --host` with the inverter's address.

### Keeping it running

To keep the daemon running on a Linux server with systemd 250 or later, use the
[service file](docs/sungrow-tui.service). Run these in the folder you unpacked or cloned:

```bash
sudo install sungrowctl /usr/local/bin/
sudo sungrowctl setup --config /etc/sungrow-tui/config.yaml
sudo install -m 644 docs/sungrow-tui.service /etc/systemd/system/
sudo systemctl enable --now sungrow-tui
```

To open the dashboard on the server, run `sungrowctl setup` as yourself, answer `n` to running the daemon and enter
`localhost` with the password. After an update, run `sudo systemctl restart sungrow-tui`. This service file has not
been tested on a server yet.

Messages are in `journalctl -u sungrow-tui` and recordings in `/var/lib/sungrow-tui`, or in
`~/.local/state/sungrow-tui` without the service file. They take about 30 MB a year.

### What it learns

From the last four weeks, the daemon works out what the home uses at each hour, what the panels make of the sunlight,
including shade, and how far off its forecasts were. The first estimates come within a day or so, and get better over the
first weeks.

### Access

The password keeps other devices on your network from reading your energy data. It is sent unencrypted, so use the
daemon on a network you trust or through a VPN, and do not open its port to the internet.

## Battery control

`dash --control` adds keys to charge or discharge the battery at a set power for a set time:

| Key | Action |
|---|---|
| `c` / `x` | Set up a charge or discharge. Arrow keys change the power and duration, `enter` then `y` starts it. |
| `s` | Stop, and return to self-consumption. |

The power is the battery's, not the grid's: discharging at 5 kW while the home uses 2 kW exports about 3 kW. The
inverter's own limits still apply.

Keep the dashboard open, as the inverter has no timer. Quitting stops the session, and if the app or connection is lost,
the inverter should return to self-consumption within a minute. Reopening it with `--control` in that minute carries on.

Discharging has been checked on a real SH15T, but charging only against a simulated inverter. Connect to the inverter's
own LAN port if you can: this writes a setting every 20 seconds, and Sungrow says its WiNet-S, WiNet-S2 and Logger1000
modules should not be written to often.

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
| | `SUNGROW_DAEMON_DATA` | `daemon.data` | see [Daemon](#keeping-it-running) |

The config file is `~/.config/sungrow-tui/config.yaml`, or under `$XDG_CONFIG_HOME` when that is set:

```yaml
host: 192.168.1.100
interval: 5s
dashboard:
  morning: 06:30 # when solar takes over again, instead of following the sun
  import_alert_w: 500
```

## Privacy

Your readings stay on your network. Only these use the internet:

- The forecast, which is off until you set a town. See [where the weather comes
  from](#where-the-weather-comes-from).
- `sungrowctl setup`, when you let it guess or look up your town.
- `sungrowctl update`, which gets the latest release from GitHub when you run it.

## Development

```bash
go vet ./... && go test -race ./...
```

Only `internal/control` writes to the inverter.

Pushing a version tag, such as `v0.1.0`, tests, builds and publishes a release.

Register numbers follow the community [SHx register
map](https://github.com/mkaiser/Sungrow-SHx-Inverter-Modbus-Home-Assistant).

## Licence

[MIT](LICENSE)
