PARCP Desktop for Linux

1. Allow regular users to access the PARCP USB adapter (needed only once):

    sudo cp 60-parcp-usb.rules /etc/udev/rules.d/
    sudo udevadm control --reload
    sudo udevadm trigger

   Without this rule the program finds the adapter, but fails to connect to it
   ("USB connect failed"). If it still fails, unplug the adapter and plug it
   in again.

2. Start the program:

    ./parcp-desktop

It needs a desktop with OpenGL and X11 (or XWayland) and glibc 2.34 or newer,
for example Ubuntu 22.04, Debian 12, Fedora 35 or anything newer. The library
for the USB adapter is built in, nothing else has to be installed.
