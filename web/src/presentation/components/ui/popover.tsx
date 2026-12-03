// Tickify custom component, written to the Zaidan registry shape (@zaidan/popover,
// https://zaidan.carere.dev/r/kobalte/popover.json). The registry could not be reached from the
// build environment, so this file wraps Kobalte's Popover directly and reuses the
// `.z-popover-*` styles that already ship in styles/base.css. See ./CUSTOM.md.
import type { PolymorphicProps } from "@kobalte/core/polymorphic";
import * as PopoverPrimitive from "@kobalte/core/popover";
import { type ComponentProps, splitProps, type ValidComponent } from "solid-js";
import { cn } from "@/presentation/lib/utils";

const Popover = (props: PopoverPrimitive.PopoverRootProps) => (
  <PopoverPrimitive.Root gutter={6} placement="bottom-start" {...props} />
);

type PopoverTriggerProps<T extends ValidComponent = "button"> = PolymorphicProps<
  T,
  PopoverPrimitive.PopoverTriggerProps<T>
>;

const PopoverTrigger = <T extends ValidComponent = "button">(props: PopoverTriggerProps<T>) => (
  <PopoverPrimitive.Trigger data-slot="popover-trigger" {...(props as PopoverTriggerProps)} />
);

type PopoverContentProps<T extends ValidComponent = "div"> = PolymorphicProps<
  T,
  PopoverPrimitive.PopoverContentProps<T>
> &
  Pick<ComponentProps<T>, "class" | "children"> & { mount?: Node };

const PopoverContent = <T extends ValidComponent = "div">(props: PopoverContentProps<T>) => {
  const [local, others] = splitProps(props as PopoverContentProps, ["class", "mount"]);
  return (
    <PopoverPrimitive.Portal mount={local.mount}>
      <PopoverPrimitive.Content
        data-slot="popover-content"
        class={cn("z-popover-content z-popover-content-logical z-50 w-72 origin-(--kb-popover-content-transform-origin) outline-hidden", local.class)}
        {...others}
      />
    </PopoverPrimitive.Portal>
  );
};

type PopoverTitleProps<T extends ValidComponent = "h3"> = PolymorphicProps<
  T,
  PopoverPrimitive.PopoverTitleProps<T>
> &
  Pick<ComponentProps<T>, "class">;

const PopoverTitle = <T extends ValidComponent = "h3">(props: PopoverTitleProps<T>) => {
  const [local, others] = splitProps(props as PopoverTitleProps, ["class"]);
  return <PopoverPrimitive.Title data-slot="popover-title" class={cn("z-popover-title", local.class)} {...others} />;
};

type PopoverDescriptionProps<T extends ValidComponent = "p"> = PolymorphicProps<
  T,
  PopoverPrimitive.PopoverDescriptionProps<T>
> &
  Pick<ComponentProps<T>, "class">;

const PopoverDescription = <T extends ValidComponent = "p">(props: PopoverDescriptionProps<T>) => {
  const [local, others] = splitProps(props as PopoverDescriptionProps, ["class"]);
  return <PopoverPrimitive.Description data-slot="popover-description" class={cn("z-popover-description", local.class)} {...others} />;
};

export { Popover, PopoverContent, PopoverDescription, PopoverTitle, PopoverTrigger };
