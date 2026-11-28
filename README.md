<p align="center"><img src="cmd/struja/images/struja.svg" alt="Struja" width="128" height="128"></p>

Struja
======

Struja shows the battery in the system tray and controls power on Linux laptops.

![Struja](cmd/struja/images/struja.gif)

Features
--------

* Charge, health, cycles, power draw and history of every battery, and the batteries of other devices
* Screen and keyboard brightness
* Power profiles
* Processor frequency and load per core, power draw, temperatures and fan speed
* Charge limit, turbo, processor frequency limits and the ThinkPad fan level
* Keep the screen on or the system awake
* Rules that notify, run a command, switch the profile or brightness, or suspend, on battery level, charger, lid, temperature or wake-up

Install
-------

    go install github.com/gen2brain/struja/cmd/struja@latest
    go install github.com/gen2brain/struja/cmd/strujad@latest
    sudo struja install-helper
    struja install

`struja install-helper` installs `strujad`, a small helper that reads the processor power and changes the charge limit, turbo, frequency limits and fan level. Each change is authorized through polkit. Everything else works without it. `struja install` adds Struja to the desktop menu.

Struja reads UPower, power-profiles-daemon or tuned-ppd, and logind, which most desktop Linux systems run.
