## 1.1.0: Push-ready

Besides cutting idle memory in half on existing servers, Tickify OS can now send push notifications to your paired phones.
It's opt-in, and every alert is encrypted on your server, so the relay delivering it can't read a word.
Queued alerts survive a clean restart, and stalled Progress Ticks now time out on the second instead of up to 15 seconds late.
Back up before you upgrade: 1.1.0 updates your database on first start, and that backup is your way back to 1.0.0.

- **TEST**: add upgrade check from the last release
- **FEAT**: deadline timers in place of polling and more resilient push alerts
- **FEAT**: request-scoped runtime, clean shutdown and reliable push delivery
- **FEAT**: Dockerfile optimization
- **FEAT**: add opt-in end-to-end encrypted push relay integration
- **CHORE**: update scripting structure and docs
- **FEAT**: add ticker filtering
- **REFACTOR**: small updates to the UI on mobile view.
- **FEAT**: update progress component implementation and tests
- **FEAT**: add dashboard favicon and apple touch icon support
- **DOCS**: add volume permissions documentation to docker compose configurations

## 1.0.0: Initial Tickify OS release

- **FEAT**: initial tickify-os commit
