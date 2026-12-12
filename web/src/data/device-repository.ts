import type { ConnectedDevice, DeviceRepository } from "../domain/devices";
import { api } from "./http";

const devices = "/api/v1/admin/devices";
const pairings = devices + "/pairings";
const pairingPath = (id: string) => `${pairings}/${encodeURIComponent(id)}`;
const devicePath = (id: string) => `${devices}/${encodeURIComponent(id)}`;

export const deviceRepository: DeviceRepository = {
  list: async () => (await api<{ devices: ConnectedDevice[] }>(devices)).devices,
  createPairing: (password, signal) => api(pairings, {
    method: "POST",
    body: JSON.stringify({ password }),
    signal,
  }),
  pairingStatus: (id, signal) => api(pairingPath(id), { signal }),
  cancelPairing: (id) => api(pairingPath(id), { method: "DELETE" }),
  rename: (id, name) => api(devicePath(id), { method: "PATCH", body: JSON.stringify({ name }) }),
  revoke: (id) => api(devicePath(id), { method: "DELETE" }),
  revokeAll: () => api(devices + "/revoke-all", { method: "POST" }),
  testPush: async (id) => { await api(devicePath(id) + "/test-push", { method: "POST" }); },
};
