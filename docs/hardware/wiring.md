# Wiring: Wemos D1 mini, WeAct 2.9" e-paper and a LiPo that charges over USB

![Wiring diagram](wiring.drawio.png)

The diagram is editable: open `wiring.drawio` in draw.io (the PNG and SVG also carry the source).
Colours follow the signal, and every ground symbol is the same node.

Status: this is a design, checked against datasheets and schematics but **not built or measured**.
Nothing here has been connected to the real parts yet.
Anything that was worked out and not measured says so.

## Parts

| Part | Notes |
|---|---|
| Wemos D1 mini (v3 or v4 style) | Has a Schottky diode and 0.5 A fuse between USB and the `5V` pin, and an ME6211 3.3 V regulator. See the check below if yours is a clone. |
| WeAct Studio 2.9" e-paper, 128x296, SSD1680 | 8-pin 2x4 header. 3.3 V logic. VCC takes 3.3 to 5 V. |
| LiPo 3.7 V 1100 mAh, 25 x 10 x 42 mm, with protection board | [Amazon B0GR14VMW5](https://www.amazon.com/dp/B0GR14VMW5). The listing says the plug is both "JST 1.25" and "Micro PH2.0". Look at the plug when it arrives. |
| TP4056 charger module | Any common one. Its own USB port is left unused. Use the IN+ and IN- pads. |
| Schottky diode, 1N5819 or SS14 | 1 A class. One piece. |
| Resistor 130 kΩ | For battery sensing. Optional but the firmware expects it. |
| Resistor 4.7 kΩ, 0402 or 0603 to match the module | Replaces the TP4056's programming resistor. |
| Two push buttons (optional) | The case has two front buttons for 6 x 6 mm tactile switches. Button A: `D1` to `G`, forgets Wi-Fi when held 3 seconds at power-up. Button B: `D6` to `G`, not used by the firmware yet. |
| Hookup wire, solder | The case has no room for connectors. See [the case notes](../../case/README.md). |

## Panel wiring

| Panel pin | Panel header | Wemos pin | GPIO | Firmware name |
|---|---|---|---|---|
| BUSY | 1 | `D2` | 4 | `EPD_BUSY` |
| RES | 2 | `D4` | 2 | `EPD_RST` |
| D/C | 3 | `D3` | 0 | `EPD_DC` |
| CS | 4 | `D8` | 15 | `EPD_CS` |
| SCL | 5 | `D5` | 14 | hardware SPI clock |
| SDA | 6 | `D7` | 13 | hardware SPI data |
| GND | 7 | `G` | | |
| VCC | 8 | `3V3` | | |

Header numbering is from WeAct's own outline drawing.
This is the wiring GxEPD2 documents for the D1 mini, and it matches `firmware/include/config.h`.

Other connections on the Wemos:

| From | To | Why |
|---|---|---|
| `D0` | `RST` | Lets the timer wake the chip from deep sleep. On v3 boards this is the solder pad SJ1 on the back, or use a wire. **Without it the device never wakes by itself.** |
| `A0` | 130 kΩ to the cell's `+` | Battery sensing. |
| `D1` | front button A to `G` | Optional forget-Wi-Fi button. |
| `D6` | front button B to `G` | Optional. Not used by the firmware yet. |

The Wemos's own reset switch is pressed through a flex tab in the case wall, so no wiring is needed for it.

`D0`, `D3`, `D4` and `D8` are boot-strapping pins.
The D1 mini has pull resistors on them and this wiring is the one GxEPD2 documents, so it is expected to boot normally, but that has not been confirmed with a panel attached.

## Power

```
USB (on the Wemos) --> Wemos Schottky --> 0.5 A fuse --> 5V pin --+--> ME6211 --> 3.3 V --> ESP8266 + panel
                                                                  |
                                                                  +--> TP4056 IN+ --> charges the cell
cell + --> Schottky (ours) -----------------------------------> 5V pin
```

- **Charging:** USB reaches the `5V` pin through the board's own diode and fuse. The TP4056 takes its input from that pin and charges the cell. You never touch the module's own USB port.
- **Running on battery:** the cell feeds the `5V` pin through the Schottky you add. The board's regulator turns that into 3.3 V. The board's own diode stops the battery's power reaching the USB port.
- **Why your Schottky is needed:** with USB plugged in the `5V` net sits at about 4.7 V. Without a diode that would be across the cell, with nothing limiting the current.
- **Why the TP4056 never charges from the battery:** on battery the `5V` net is the cell voltage minus the diode drop, so it is always below the cell. The charger sees no input and stays idle.

Do not connect the cell to the `3V3` pin.
A full cell is 4.2 V and the ESP8266 is rated to 3.6 V.

### Charge current

The TP4056 sets its charge current with one resistor: current = 1200 / R, with R in kΩ and the current in mA (datasheet formula).
Most modules ship with 1.2 kΩ, which is 1 A.

| R | Charge current |
|---|---|
| 1.2 kΩ (typical module) | 1000 mA |
| 3 kΩ | 400 mA |
| 4.7 kΩ (chosen) | about 255 mA |
| 6 kΩ | 200 mA |

Replace it with 4.7 kΩ **before** first use, for three reasons:

- 1 A is about 0.9C for this cell. The listing gives only a discharge rating, so a gentler charge is the safe choice.
- A USB 2 port is only specified for 500 mA.
- The Wemos's fuse is 0.5 A, and the board itself draws up to a few hundred mA during a Wi-Fi burst, which comes out of that same fuse.

About 255 mA charges 1100 mAh in roughly five hours.
The module's resistor is the one marked `122` (1.2 kΩ).

### Voltage while running on battery (worked out from datasheets)

The cell voltage, minus the diode drop (about 0.25 to 0.3 V), minus the fuse (a few tens of mV), has to exceed 3.3 V plus the ME6211's dropout (120 mV at 100 mA, 260 mV at 200 mA, typical).
That means the 3.3 V rail holds while the cell is above about 3.8 V under Wi-Fi load, then it sags with the cell.
The ESP8266 keeps working down to about 3.0 V, which is a cell around 3.45 V.
The last slice of the cell's capacity is therefore not usable.
A low-drop diode, such as a P-channel MOSFET ideal diode, would recover some of it. It is a refinement, not needed to start.

### Battery sensing

The Wemos already has a 220 kΩ and 100 kΩ divider on `A0`, built for 3.3 V.
A full cell would overflow the ADC, so a 130 kΩ resistor in series with the cell raises the range to 4.5 V full scale: the ADC sees `V x 100 / (130 + 220 + 100)`.
At 4.2 V that is 0.93 V, under the 1.0 V limit.
The firmware's `BATTERY_FULLSCALE_V` is 4.5 for this reason, and a reading under 2 V is treated as "nothing wired".
Expect an error of a few percent from the ESP8266's ADC.

### Expected battery life (an estimate, not a measurement)

| Item | Figure | Source |
|---|---|---|
| ME6211 supply current | about 40 µA | datasheet, typical |
| TP4056 input current when idle | about 55 µA | datasheet, typical |
| Battery sensing divider | about 9 µA at 4.2 V | calculated |
| ESP8266 deep sleep plus CH340C and LED | unknown, perhaps 100 µA | not measured |
| One wake, about 6 s of Wi-Fi at about 80 mA | about 0.13 mAh | assumed |

A wake every 15 minutes comes to about 13 mAh a day, plus about 5 mAh a day of sleep current.
With roughly 85 % of 1100 mAh usable, that is about **six weeks**.
Treat it as a guess until you measure it.
The firmware reports battery voltage on every wake, so a week of readings will show the real rate.

## Before you connect the battery

Do these with a multimeter and nothing attached.

1. **Board diode.** With the Wemos not powered, measure from the USB connector's 5 V pin to the `5V` header pin in diode mode. You should see a diode drop one way and open the other. If your board is a clone that lacks the diode, the design still works, but the USB connector will sit at the battery's voltage when no cable is plugged in.
2. **USB-C or micro.** Both are electrically the same here. Only the connector differs. The case notes say which one you told us.
3. **Charge resistor.** Confirm the module's programming resistor reads 4.7 kΩ after the swap.
4. **Diode direction.** With the diode in circuit, the bar (cathode) faces the `5V` pin side.
5. **Battery plug and polarity.** Compare the plug to what you are wiring it to. A wrong-way plug is a short circuit.
6. **First power-up on USB only**, battery disconnected. The module's red LED should not light, because no battery is connected.
7. Then connect the battery. The LED should light while it charges and the other colour when full.

Charge the cell where you can watch it the first few times.

## Assembly order

1. Solder the 4.7 kΩ onto the TP4056 and check it.
2. Solder the `D0` to `RST` link or bridge SJ1.
3. Wire the panel's eight pins to the Wemos. Use short flexible wire, soldered directly. Remove the panel's header pins first if it has them, or the stack will not fit the case.
4. Flash and test the panel on USB alone before adding any battery parts.
5. Add the TP4056, the diode and the battery sensing.
6. Test charging, then running on battery with USB unplugged.
7. Only then close the case.
