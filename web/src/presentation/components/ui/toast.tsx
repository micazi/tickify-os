// Adapted from the Zaidan Kobalte toast registry; uses Tickify's existing theme.
import CircleCheck from "lucide-solid/icons/circle-check";
import Info from "lucide-solid/icons/info";
import LoaderCircle from "lucide-solid/icons/loader-circle";
import OctagonX from "lucide-solid/icons/octagon-x";
import TriangleAlert from "lucide-solid/icons/triangle-exclamation-point";
import type { Component, JSX } from "solid-js";
import { Toaster as Sonner, type ToasterProps } from "solid-sonner";
import { buttonVariants } from "@/presentation/components/ui/button";

const Toaster: Component<ToasterProps> = (props) => (
  <Sonner
    class="tickify-toaster toaster group"
    position="bottom-right"
    dir="ltr"
    expand
    visibleToasts={3}
    closeButton
    pauseWhenPageIsHidden
    offset={24}
    mobileOffset={16}
    gap={10}
    icons={{
      success: <CircleCheck aria-hidden="true" class="size-4" />,
      info: <Info aria-hidden="true" class="size-4" />,
      warning: <TriangleAlert aria-hidden="true" class="size-4" />,
      error: <OctagonX aria-hidden="true" class="size-4" />,
      loading: <LoaderCircle aria-hidden="true" class="size-4 animate-spin" />,
    }}
    style={{
      "--normal-bg": "var(--popover)",
      "--normal-text": "var(--popover-foreground)",
      "--normal-border": "var(--border)",
      "--border-radius": "var(--radius)",
    } as JSX.CSSProperties}
    {...props}
  />
);

export const toastCloseClass = buttonVariants({ variant: "ghost", size: "icon-xs" });
export { Toaster };
