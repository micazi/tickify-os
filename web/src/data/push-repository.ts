import type { PushRelayStatus, PushRepository } from "../domain/push";
import { api } from "./http";

const relay = "/api/v1/admin/push-relay";

export const pushRepository: PushRepository = {
  status: () => api<PushRelayStatus>(relay),
  saveKey: (key) => api<PushRelayStatus>(relay, { method: "PUT", body: JSON.stringify({ key }) }),
  removeKey: () => api(relay, { method: "DELETE" }),
  test: () => api<PushRelayStatus>(relay + "/test", { method: "POST" }),
};
