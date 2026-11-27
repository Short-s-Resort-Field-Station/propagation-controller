# Live test view

A test page served by the camera box itself, for aiming a camera and seeing
what the software picks out. It is not part of the controller's dashboard.

- `shelfeye.py` straightens the fisheye picture, warps the tray to a view from
  above, finds the pots and marks the leaves in each.
- `livesee.py` serves the page on port 8099 and reads the shelf's batches and
  light state from the controller.
- `livesee.html` is the page.

Run on the Jetson, in the host venv:

    OPENBLAS_CORETYPE=ARMV8 ~/vision/venv/bin/python livesee.py

State on 2026-11-26, first real camera (IMX219-160 on Shelf 2, temporary mount):
31 of roughly 35 pots found, pale and red seedlings mostly detected. Known
gaps: faint pink seedlings read as empty, back rows hidden by taller plants,
a few stray boxes, tray corners and lens strength set by eye in the code.
The page has no sign-in and shows the room; keep it on the home network.
