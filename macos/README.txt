PARCP Desktop for macOS 13 or newer, both Apple Silicon and Intel.

First drag "PARCP Desktop" to your Applications folder.

The program is not notarized by Apple, so macOS refuses to open it for the
first time ("Apple could not verify..."). You have to allow it once:

1. Open PARCP Desktop and close the warning with "Done" (or "Cancel").
   Do not choose "Move to Trash".
2. Open System Settings > Privacy & Security and scroll down to Security.
3. Next to the message about PARCP Desktop click "Open Anyway" and confirm.
   The button is there only for about an hour after step 1.

Or do the same with one command in Terminal:

    xattr -dr com.apple.quarantine "/Applications/PARCP Desktop.app"

Do this only if you downloaded the program from its official page:
https://github.com/joysfera/parcp-desktop/releases
