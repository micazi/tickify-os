import { Card } from "@/presentation/components/ui/card";
import { Button } from "@/presentation/components/ui/button";
import QrCode from "lucide-solid/icons/qr-code";
import { createDeviceController, type DeviceProps } from "./device-controller";
import { DeviceList } from "./DeviceList";
import { PairingDialog } from "./PairingDialog";

export function ConnectedDevices(props: DeviceProps) {
  const controller = createDeviceController(props);
  const { devicesBusy, openPairDialog } = controller;
  return (
    <Card class="tickify-admin-section px-0 py-7">
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div class="min-w-0 flex-1">
          <h2 class="font-display text-xl font-bold">{props.t("devices.title")}</h2>
          <p class="mt-1 text-sm tickify-muted">{props.t("devices.help")}</p>
        </div>
        <Button id="pair-device-trigger" type="button" disabled={devicesBusy()} onClick={openPairDialog}>
          <QrCode aria-hidden="true" class="size-4" />
          {props.t("devices.pair")}
        </Button>
      </div>

      <DeviceList t={props.t} language={props.language} timeZone={props.timeZone} controller={controller} />
      <PairingDialog t={props.t} publicURL={props.publicURL} controller={controller} />
    </Card>
  );
}
