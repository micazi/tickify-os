import * as DialogPrimitive from "@kobalte/core/dialog";
import type { PolymorphicProps } from "@kobalte/core/polymorphic";
import X from "lucide-solid/icons/x";
import type { Component, ComponentProps, ValidComponent } from "solid-js";
import { mergeProps, Show, splitProps } from "solid-js";
import { cn } from "@/presentation/lib/utils";
import { Button } from "@/presentation/components/ui/button";

const Dialog: Component<DialogPrimitive.DialogRootProps> = (props) => <DialogPrimitive.Root data-slot="dialog" {...props} />;
type TriggerProps<T extends ValidComponent = "button"> = PolymorphicProps<T, DialogPrimitive.DialogTriggerProps<T>>;
const DialogTrigger = <T extends ValidComponent = "button">(props: TriggerProps<T>) => <DialogPrimitive.Trigger data-slot="dialog-trigger" {...props} />;
const DialogPortal = (props: DialogPrimitive.DialogPortalProps) => <DialogPrimitive.Portal data-slot="dialog-portal" {...props} />;
type ContentProps<T extends ValidComponent = "div"> = PolymorphicProps<T, DialogPrimitive.DialogContentProps<T>> & Pick<ComponentProps<T>, "class" | "children"> & { showCloseButton?: boolean };
const DialogContent = <T extends ValidComponent = "div">(props: ContentProps<T>) => {
  const merged = mergeProps({ showCloseButton: true } as ContentProps<T>, props);
  const [local, others] = splitProps(merged, ["class", "children", "showCloseButton"]);
  return <DialogPortal><DialogPrimitive.Overlay data-slot="dialog-overlay" class="z-dialog-overlay fixed inset-0 isolate z-50" /><DialogPrimitive.Content data-slot="dialog-content" class={cn("z-dialog-content fixed top-1/2 left-1/2 z-50 w-full -translate-x-1/2 -translate-y-1/2 outline-none", local.class)} {...others}>{local.children}<Show when={local.showCloseButton}><DialogPrimitive.CloseButton as={Button} variant="ghost" size="icon-sm" data-slot="dialog-close" class="z-dialog-close"><X /><span class="sr-only">Close</span></DialogPrimitive.CloseButton></Show></DialogPrimitive.Content></DialogPortal>;
};
type HeaderProps = ComponentProps<"div">;
const DialogHeader = (props: HeaderProps) => { const [local, others] = splitProps(props, ["class"]); return <div data-slot="dialog-header" class={cn("z-dialog-header flex flex-col", local.class)} {...others} />; };
type FooterProps = ComponentProps<"div">;
const DialogFooter = (props: FooterProps) => { const [local, others] = splitProps(props, ["class"]); return <div data-slot="dialog-footer" class={cn("z-dialog-footer flex flex-col-reverse gap-2 sm:flex-row sm:justify-end", local.class)} {...others} />; };
type TitleProps<T extends ValidComponent = "h2"> = PolymorphicProps<T, DialogPrimitive.DialogTitleProps<T>> & Pick<ComponentProps<T>, "class">;
const DialogTitle = <T extends ValidComponent = "h2">(props: TitleProps<T>) => { const [local, others] = splitProps(props as TitleProps, ["class"]); return <DialogPrimitive.Title data-slot="dialog-title" class={cn("z-dialog-title z-font-heading", local.class)} {...others} />; };
type DescriptionProps<T extends ValidComponent = "p"> = PolymorphicProps<T, DialogPrimitive.DialogDescriptionProps<T>> & Pick<ComponentProps<T>, "class">;
const DialogDescription = <T extends ValidComponent = "p">(props: DescriptionProps<T>) => { const [local, others] = splitProps(props as DescriptionProps, ["class"]); return <DialogPrimitive.Description data-slot="dialog-description" class={cn("z-dialog-description", local.class)} {...others} />; };
export { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger };
