import { createMemo, createSignal, Show } from "solid-js";
import EyeIcon from "lucide-solid/icons/eye";
import EyeOffIcon from "lucide-solid/icons/eye-off";
import { Field, FieldLabel } from "@/presentation/components/ui/field";
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from "@/presentation/components/ui/input-group";
import { passwordPresentation } from "./password-field";

type Props = {
  id: string;
  label: string;
  showLabel: string;
  hideLabel: string;
  value: string;
  onInput: (value: string) => void;
  autocomplete: string;
  required?: boolean;
  minLength?: number;
  disabled?: boolean;
  class?: string;
};

export function PasswordField(props: Props) {
  const [visible, setVisible] = createSignal(false);
  const presentation = createMemo(() => passwordPresentation(visible(), props.showLabel, props.hideLabel));

  return <Field class={props.class}>
    <FieldLabel for={props.id}>{props.label}</FieldLabel>
    <InputGroup>
      <InputGroupInput
        id={props.id}
        type={presentation().type}
        value={props.value}
        onInput={(event) => props.onInput(event.currentTarget.value)}
        autocomplete={props.autocomplete}
        required={props.required}
        minLength={props.minLength}
        disabled={props.disabled}
      />
      <InputGroupAddon align="inline-end">
      <InputGroupButton
        type="button"
        size="icon-sm"
        aria-label={presentation().action}
        title={presentation().action}
        aria-pressed={visible()}
        onClick={() => setVisible((current) => !current)}
      >
        <Show when={visible()} fallback={<EyeIcon aria-hidden="true" class="size-4" />}>
          <EyeOffIcon aria-hidden="true" class="size-4" />
        </Show>
      </InputGroupButton>
      </InputGroupAddon>
    </InputGroup>
  </Field>;
}
