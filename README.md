# PARCP Desktop

A file manager with two panels for copying files between a modern computer and
an old one, usually an Atari ST, TT or Falcon. Your files are on the left, the
files of the other computer on the right.

![PARCP Desktop with local files on the left and a drive of an Atari on the right](docs/screenshot.png)

This is [PARCP](https://github.com/joysfera/parcp), connecting computers since
1996, now as a modern graphical application for Windows, macOS and Linux.

## What you need

- **The [PARCP-USB adapter](https://joy.sophics.cz/parcp/parcp-usb.html).** It
  plugs into the parallel (printer) port of the old computer and connects to
  yours with an ordinary USB cable. No driver is needed.
- **PARCP on the other computer**, running as a server. You can get it from the
  [PARCP download page](https://joy.sophics.cz/parcp/download.htm). The latest
  version is recommended, but any version since 3.80 should work.

PARCP Desktop does not support the PARCP cable between two parallel ports. Use
the original PARCP for that.

## Download

Get the package for your system from the
[releases page](https://github.com/joysfera/parcp-desktop/releases). The
*Development snapshot* there is built automatically from the latest source code.

| System | Package | Notes |
|---|---|---|
| Windows (64-bit) | `windows-x86_64.zip` | Unpack it and run `parcp-desktop.exe`. |
| Windows without OpenGL | `windows-x86_64-software-opengl.zip` | For virtual machines, or if the plain package does not start. Run `PARCP Desktop.cmd`. |
| macOS 13 or newer | `macos-universal.zip` | For Apple Silicon and Intel. The program is not notarized, so macOS has to be told to open it, see the enclosed `README.txt`. |
| Linux on a PC | `linux-x86_64.tar.gz` | Needs glibc 2.34 or newer (Ubuntu 22.04, Debian 12, Fedora 35...) and the udev rule below. |
| Linux on ARM | `linux-aarch64.tar.gz` | 64-bit only, otherwise the same as above. |

### Linux: access to the adapter

Regular users may not access the adapter until you install the enclosed rule:

```sh
sudo cp 60-parcp-usb.rules /etc/udev/rules.d/
sudo udevadm control --reload
sudo udevadm trigger
```

If connecting still fails, unplug the adapter and plug it in again.

## Getting started

1. Connect the adapter to both computers.
2. Start the PARCP server on the other computer.
3. Start PARCP Desktop. It connects by itself if the server is ready, otherwise
   click **Connect**.
4. Select files in one panel and press **F5** to copy them to the other one.

If you do not like file managers with two panels, you can do with the right one
only:

- To send files to the other computer, drop them on the window, or use *Transfer >
  Upload a file*. They are copied to the folder that is open in the right panel.
- To get files from the other computer, select them in the right panel, use
  *Transfer > Download to* and choose where to save them.

When you quit, the server keeps waiting for another connection. To end it as
well, choose *File > Stop PARCP server*.

## Features

- Copies, moves and deletes files and whole folders, and creates folders
- Views files (**F3**) as text or in hexadecimal, on both computers
- Edits files (**F4**), also those on the other computer: when you save the file
  in your editor, PARCP Desktop offers to send it back
- Supports drag & drop into its window: files and folders dropped from your file
  manager are copied to the open folder of the other computer. Dragging files out
  of the window is not supported, use *Transfer > Download to* for that.
- Verifies the transferred data with checksums
- Goes on when some files cannot be read, and lists them at the end
- Can be controlled with the keyboard alone

### Keyboard

| Key | Action |
|---|---|
| Tab | Switch panels |
| Enter, → | Open the folder |
| Backspace, ← | Go to the folder above, and from the top one to the list of drives |
| Space, Insert | Select the file |
| Ctrl+A, `*` | Select all, invert the selection |
| Letters | Jump to a file by its name |
| F3, F4 | View, edit |
| F5, F6 | Copy, move to the other panel |
| F7, F8 | Create a folder, delete |
| F9 | Settings |
| F10, Ctrl+Q | Quit |
| Ctrl+R | Refresh |
| 3 to 9, 0 | The same as F3 to F9 and F10 |

With the mouse, click a file to select it and double-click a folder to open it.
You can also type a path into the field above the files.

## Good to know

- **Existing files:** the settings say what happens to a file that already
  exists: *Replace*, *Skip* or *Ask*. By default, older files are replaced and
  PARCP Desktop asks about the newer ones.
- **Big folders:** the other computer lists 256 files of a folder by default.
  You can raise *Directory lines* in the settings up to 511, which takes more of
  its memory.
- **Slow computers:** *Collect info on server* counts the files before copying
  them from the other computer. It is off by default, because it takes long on
  an Atari ST.
- **Settings** are stored in `.config/parcp-desktop/parcp.cfg` in your home
  folder, on all systems.

If something does not work, please
[open an issue](https://github.com/joysfera/parcp-desktop/issues). Mention your
system, the version from *Help > About PARCP Desktop*, and the other computer
with its version of PARCP.

## Building from source

You need Go 1.22 or newer, a C compiler and [HIDAPI](https://github.com/libusb/hidapi).
On Ubuntu 24.04, Debian 13 or newer (older ones have a too old Go):

```sh
sudo apt install golang gcc pkg-config libhidapi-dev libgl1-mesa-dev xorg-dev
git clone https://github.com/joysfera/parcp-desktop
cd parcp-desktop
go build
go test ./...
```

The first build takes several minutes. The packages for all systems are built by
[build.sh](.github/scripts/build.sh), which also shows what is needed on macOS
and Windows (MSYS2).

PARCP Desktop is written in Go with the [Fyne](https://fyne.io) toolkit. The
directory `protocol` contains the PARCP protocol and the communication with the
adapter, `ui` the rest. The protocol follows the original
[PARCP](https://github.com/joysfera/parcp) exactly, including the order of the
commands and the waiting between them, so please keep it that way in your
changes.

## Author

PARCP, PARCP-USB and PARCP Desktop were created by Petr Stehlík.
More about them: https://joy.sophics.cz/parcp/

## Licence

PARCP Desktop is free software under the
[GNU General Public License, version 3](LICENSE), the same as PARCP.
