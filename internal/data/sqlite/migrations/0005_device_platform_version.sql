-- Add platform OS version metadata to connected mobile devices.
ALTER TABLE connected_devices ADD COLUMN platform_version TEXT NOT NULL DEFAULT '';
