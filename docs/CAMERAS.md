# Shelf cameras

The shelf cameras are no longer part of the controller. Since 2026-11-30 they
are the `vision` add-on: a separate program with its own repository
(`propagation-vision`, private), release, database and systemd service. The
camera box programs that ran on the Jetson moved there too, and so did this
document's description of the cameras, their API and their tab.

How the add-on plugs into the controller (the proxy under `/api/v1/vision`,
the identity headers, the event door and the `cameras` notifications, the
dashboard tab, the updater and the one-time move of the `vision_*` tables) is
in [`ADDONS.md`](ADDONS.md).
