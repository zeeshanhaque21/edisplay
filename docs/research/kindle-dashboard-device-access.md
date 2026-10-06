# Kindle read-only SSH inspection

The user supplied `ssh root@192.168.68.133 -p 2222` and clarified that no password is set.
Key-only BatchMode authentication failed; sending a single empty password through a bounded PTY session succeeded.
This is not evidence that an SSH key is required.
No password guessing, credential acquisition, package installation, process restart or UI interaction occurred.

## Verified device metadata

- Firmware: `Kindle 5.18.3 (~~otaVersion~~)`.
- Architecture: `armv7l`.
- Kernel: `4.9.77-lab126`.
- `fbset -s`: active 1860 by 2480, virtual 1872 by 4960, 8 bits per pixel.
- Virtual geometry reflects stride/buffer allocation, not an enlarged panel.
- Existing binary: `/mnt/us/extensions/edisplay-kindle/bin/edisplay-kindle`, 1,598,296 bytes.
- Existing launch script: `/mnt/us/extensions/edisplay-kindle/bin/launch.sh`, 335 bytes.
- `/usr/bin/lipc-probe` and `/usr/bin/lipc-get-prop` are installed.
- GTK2 input module: `/usr/lib/gtk-2.0/2.10.0/immodules/libinput.so.1.0`.

The input-module strings expose `Kindle Input Method`, `com.lab126.gtkInputMethod`, `keyboardCommit`, `keyboardGetSurround`, `keyboardDelete`, `keyboardReplace` and `com.lab126.keyboard`.
These establish a native input-method implementation exists, not that the dashboard currently invokes or correctly dismisses it.
Actual on-screen key taps, focus transfer, Done/Cancel behavior and exit cleanup must still be tested.
No screenshot of the user's reading or notes was taken.
An 8-bit framebuffer does not by itself prove the application enforces the requested 16 grayscale values without dithering.

## Operator recipe and boundaries

Use password authentication with a PTY, disable public-key attempts for this probe and answer the single password prompt with an empty line.
The tested SSH options were `ConnectTimeout=8`, `PreferredAuthentications=password,keyboard-interactive`, `PubkeyAuthentication=no` and `NumberOfPasswordPrompts=1`.
Host-side probes used standard-library Python `pty`, `select` and a bounded timeout; no SSH helper package was installed.
Read-only commands were `uname -a`, `/etc/prettyversion.txt`, framebuffer metadata, the extension binary directory listing and input-module metadata.
`lipc-probe -h` is unsupported but returned its usage; `-l` lists service names, and omitting `-v` avoids retrieving property values.
Do not dump credential files or general environment/process state to investigate keyboard support.
Keep actual package installation and disruptive device/UI tests separate from these read-only inspections and behind the repaired-client acceptance gate.
