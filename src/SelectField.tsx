import { useState, type ReactNode } from "react";
import * as Select from "@radix-ui/react-select";
import { Check, ChevronDown, ChevronUp } from "lucide-react";

interface Choice {
  value: string;
  label: string;
  count?: number;
}

interface Props {
  label: string;
  value: string;
  options: Choice[];
  onChange: (value: string) => void;
  icon?: ReactNode;
  className?: string;
  disabled?: boolean;
}

// Radix reserves the empty string for a cleared selection. The filters use it
// as a real option, so all values get the same reversible prefix.
export function SelectField({
  label,
  value,
  options,
  onChange,
  icon,
  className = "",
  disabled,
}: Props) {
  const [button, setButton] = useState<HTMLButtonElement | null>(null);
  const current = options.find((option) => option.value === value);
  return (
    <Select.Root
      value={"@" + value}
      onValueChange={(v) => onChange(v.slice(1))}
      disabled={disabled}
    >
      <Select.Trigger
        type="button"
        ref={setButton}
        className={"selectField " + className}
        aria-label={label + "：" + (current?.label || value)}
        title={label + "：" + (current?.label || value)}
      >
        {icon}
        <span className="ellipsis grow">
          {current?.label || value || label}
        </span>
        <Select.Icon asChild>
          <ChevronDown className="selectChevron" />
        </Select.Icon>
      </Select.Trigger>
      <Select.Portal container={button?.closest("dialog") ?? undefined}>
        <Select.Content
          position="popper"
          className="selectMenu"
          align="start"
          sideOffset={5}
          collisionPadding={10}
        >
          <Select.ScrollUpButton className="selectScroll">
            <ChevronUp />
          </Select.ScrollUpButton>
          <Select.Viewport className="selectViewport">
            {options.map((option) => (
              <Select.Item
                key={option.value}
                className="selectOption"
                value={"@" + option.value}
                title={option.label}
                textValue={option.label}
              >
                <span className="mark">
                  <Select.ItemIndicator>
                    <Check />
                  </Select.ItemIndicator>
                </span>
                <Select.ItemText>{option.label}</Select.ItemText>
                {option.count != null && (
                  <small>{option.count.toLocaleString()}</small>
                )}
              </Select.Item>
            ))}
          </Select.Viewport>
          <Select.ScrollDownButton className="selectScroll">
            <ChevronDown />
          </Select.ScrollDownButton>
        </Select.Content>
      </Select.Portal>
    </Select.Root>
  );
}
