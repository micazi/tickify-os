import { createEffect, createMemo, createSignal, onCleanup, onMount } from "solid-js";
import { notify } from "../notifications";
import { qrDataURL } from "../admin/display";
import { localizedError, type Language } from "../i18n";
import { buildPairingURI, isLoopbackURL, normalizeServerURL } from "./pairing-display";
import type { ConnectedDevice, CreatedPairing, DeviceRepository } from "../../domain/devices";

export type DeviceProps = {
  repository: DeviceRepository;
  t: (key: string, values?: Record<string, string | number>) => string;
  language: Language;
  timeZone: string;
  publicURL: string;
};

type PairPhase = "confirm" | "active" | "paired" | "expired";

export function createDeviceController(props: DeviceProps) {
  const [devices, setDevices] = createSignal<ConnectedDevice[]>([]);
  const [loading, setLoading] = createSignal(true);
  const [loadError, setLoadError] = createSignal("");
  const [devicesBusy, setDevicesBusy] = createSignal(false);

  const [pairOpen, setPairOpen] = createSignal(false);
  const [pairPhase, setPairPhase] = createSignal<PairPhase>("confirm");
  const [confirmPassword, setConfirmPassword] = createSignal("");
  const [pairSubmitting, setPairSubmitting] = createSignal(false);
  const [pairError, setPairError] = createSignal("");
  const [pairing, setPairing] = createSignal<CreatedPairing | undefined>();
  const [pairedDevice, setPairedDevice] = createSignal<ConnectedDevice | undefined>();
  const [qrImage, setQRImage] = createSignal("");
  const [secondsLeft, setSecondsLeft] = createSignal(0);
  const [now, setNow] = createSignal(Date.now());

  const [renameTarget, setRenameTarget] = createSignal<ConnectedDevice | undefined>();
  const [renameValue, setRenameValue] = createSignal("");
  const [renameError, setRenameError] = createSignal("");

  let pollTimer: number | undefined;
  let countdownTimer: number | undefined;
  let pollController: AbortController | undefined;
  let createRequest: { abort: AbortController; cancelOnResult: boolean } | undefined;
  let qrGeneration = 0;
  let dialogOpenGeneration = 0;

  const formatDate = (value: string) => new Date(value).toLocaleString(props.language, { timeZone: props.timeZone });

  const copyText = (text: string) =>
    notify.copy(text, { success: props.t("common.copied"), error: props.t("notifications.copy_failed") });

  // The address comes from the server and is not editable here: a wrong address is fixed by opening the dashboard from the right one.
  const pairingServerURL = createMemo(() => normalizeServerURL(pairing()?.server_url || props.publicURL) ?? "");
  const loopbackServerURL = createMemo(() => isLoopbackURL(pairingServerURL()));
  const pairingBlocked = createMemo(() => !pairingServerURL() || loopbackServerURL());
  const pairingURI = createMemo(() => {
    const active = pairing();
    const url = pairingServerURL();
    if (!active || !url) return "";
    return buildPairingURI(url, active.code, active.server_title);
  });

  function stopTimersAndRequests() {
    if (pollTimer !== undefined) {
      window.clearTimeout(pollTimer);
      pollTimer = undefined;
    }
    if (countdownTimer !== undefined) {
      window.clearInterval(countdownTimer);
      countdownTimer = undefined;
    }
    pollController?.abort();
    pollController = undefined;
    createRequest?.abort.abort();
    createRequest = undefined;
  }

  let disposed = false;
  onCleanup(() => {
    disposed = true;
    dialogOpenGeneration++;
    qrGeneration++;
    stopTimersAndRequests();
  });

  async function refreshDevices() {
    if (disposed) return;
    setLoading(true);
    setLoadError("");
    try {
      const devices = await props.repository.list();
      if (!disposed) setDevices(devices);
    } catch (cause) {
      setLoadError(localizedError(props.language, cause));
    } finally {
      setLoading(false);
    }
  }

  onMount(() => {
    void refreshDevices();
    const clock = window.setInterval(() => setNow(Date.now()), 30_000);
    onCleanup(() => window.clearInterval(clock));
  });

  createEffect(() => {
    const uri = pairingURI();
    const gen = ++qrGeneration;
    if (!uri) {
      setQRImage("");
      return;
    }
    void qrDataURL(uri).then((url) => {
      if (gen === qrGeneration) setQRImage(url);
    }).catch(() => {
      if (gen === qrGeneration) setQRImage("");
    });
  });

  function focusElement(id: string) {
    queueMicrotask(() => document.getElementById(id)?.focus());
  }

  function startCountdown(totalSeconds: number) {
    if (countdownTimer !== undefined) window.clearInterval(countdownTimer);
    const deadlineMs = Date.now() + totalSeconds * 1000;
    const tick = () => {
      const remaining = Math.max(0, Math.ceil((deadlineMs - Date.now()) / 1000));
      setSecondsLeft(remaining);
      if (remaining <= 0 && pairPhase() === "active") {
        stopTimersAndRequests();
        setPairPhase("expired");
        focusElement("pair-expired-title");
      }
    };
    tick();
    if (pairPhase() === "active") countdownTimer = window.setInterval(tick, 1000);
  }

  function schedulePoll(pairingId: string, openGen: number) {
    const isActive = () => pairOpen() && pairPhase() === "active" && openGen === dialogOpenGeneration
      && pairing()?.id === pairingId;
    if (!isActive()) return;
    pollTimer = window.setTimeout(async () => {
      if (!isActive()) return;
      pollController?.abort();
      const controller = new AbortController();
      pollController = controller;
      const isCurrent = () => pollController === controller && isActive();
      try {
        const res = await props.repository.pairingStatus(pairingId, controller.signal);
        if (!isCurrent()) return;
        if (res.status === "paired") {
          stopTimersAndRequests();
          setPairedDevice(res.device);
          setPairPhase("paired");
          void refreshDevices();
          focusElement("pair-paired-title");
          return;
        }
        if (res.status === "expired") {
          stopTimersAndRequests();
          setPairPhase("expired");
          focusElement("pair-expired-title");
          return;
        }
      } catch (cause) {
        if (!isCurrent() || (cause instanceof Error && cause.name === "AbortError")) return;
        if (cause instanceof Error && cause.message === "admin session required") {
          stopTimersAndRequests();
          setPairError(localizedError(props.language, cause));
          return;
        }
      }
      schedulePoll(pairingId, openGen);
    }, 2000);
  }

  function openPairDialog() {
    dialogOpenGeneration++;
    stopTimersAndRequests();
    setConfirmPassword("");
    setPairError("");
    setPairing(undefined);
    setPairedDevice(undefined);
    setQRImage("");
    setSecondsLeft(0);
    setPairPhase("confirm");
    setPairOpen(true);
    focusElement("pair-confirm-password");
  }

  function closePairDialog() {
    if (pairSubmitting()) {
      if (createRequest) createRequest.cancelOnResult = true;
      dialogOpenGeneration++;
      stopTimersAndRequests();
      setPairSubmitting(false);
    } else {
      dialogOpenGeneration++;
      const active = pairing();
      const wasPending = pairPhase() === "active" && !!active;
      stopTimersAndRequests();
      if (wasPending && active) {
        void props.repository.cancelPairing(active.id)
          .catch(() => undefined)
          .finally(() => { void refreshDevices(); });
      }
    }
    setConfirmPassword("");
    setPairError("");
    setPairing(undefined);
    setPairOpen(false);
    focusElement("pair-device-trigger");
  }

  async function submitPasswordForPairing(event: SubmitEvent) {
    event.preventDefault();
    if (pairSubmitting()) return;
    const password = confirmPassword();
    if (!password) return;
    const openGen = dialogOpenGeneration;
    setPairSubmitting(true);
    setPairError("");
    createRequest?.abort.abort();
    const request = { abort: new AbortController(), cancelOnResult: false };
    createRequest = request;
    try {
      const created = await props.repository.createPairing(password, request.abort.signal);
      if (!pairOpen() || openGen !== dialogOpenGeneration) {
        if (request.cancelOnResult || !disposed) {
          void props.repository.cancelPairing(created.id).catch(() => undefined);
        }
        return;
      }
      setConfirmPassword("");
      setPairing(created);
      setPairPhase("active");
      startCountdown(created.expires_in_seconds);
      schedulePoll(created.id, openGen);
      focusElement("pair-active-title");
    } catch (cause) {
      if (openGen !== dialogOpenGeneration || (cause instanceof Error && cause.name === "AbortError")) return;
      setPairError(localizedError(props.language, cause));
    } finally {
      if (createRequest === request) createRequest = undefined;
      if (openGen === dialogOpenGeneration) setPairSubmitting(false);
    }
  }


  async function submitRename(event: SubmitEvent) {
    event.preventDefault();
    const target = renameTarget();
    if (!target || devicesBusy()) return;
    setDevicesBusy(true);
    setRenameError("");
    try {
      await props.repository.rename(target.id, renameValue().trim());
      setRenameTarget(undefined);
      notify.success(props.t("common.saved"));
      await refreshDevices();
    } catch (cause) {
      setRenameError(localizedError(props.language, cause));
    } finally {
      setDevicesBusy(false);
    }
  }

  async function revokeDevice(id: string) {
    if (devicesBusy()) return;
    setDevicesBusy(true);
    try {
      await props.repository.revoke(id);
      notify.success(props.t("devices.revoked"));
      await refreshDevices();
    } catch (cause) {
      notify.error(localizedError(props.language, cause));
    } finally {
      setDevicesBusy(false);
    }
  }

  async function sendTestPush(id: string) {
    if (devicesBusy()) return;
    setDevicesBusy(true);
    try {
      await props.repository.testPush(id);
      notify.success(props.t("devices.test_push_sent"));
    } catch (cause) {
      notify.error(localizedError(props.language, cause));
    } finally {
      setDevicesBusy(false);
    }
  }

  async function revokeAllDevices() {
    if (devicesBusy()) return;
    setDevicesBusy(true);
    try {
      await props.repository.revokeAll();
      notify.success(props.t("devices.revoked_all"));
      await refreshDevices();
    } catch (cause) {
      notify.error(localizedError(props.language, cause));
    } finally {
      setDevicesBusy(false);
    }
  }

  return {
    devices, loading, loadError, devicesBusy, pairOpen,
    pairPhase, confirmPassword, setConfirmPassword, pairSubmitting, pairError,
    pairing, pairedDevice, qrImage, secondsLeft, now,
    renameTarget, setRenameTarget, renameValue, setRenameValue, renameError,
    setRenameError, formatDate, copyText, pairingServerURL, loopbackServerURL,
    pairingBlocked, pairingURI, refreshDevices, openPairDialog, closePairDialog,
    submitPasswordForPairing, submitRename, revokeDevice, revokeAllDevices, sendTestPush,
  };
}
