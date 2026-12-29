import { useEffect, useState } from "react";

interface Props {
  value: number;
  onChange: (value: number) => void; // NaN, mens feltet er tomt eller ikke er et tal
  label: string;
  disabled?: boolean;
  className?: string;
}

/** Et talfelt, der kan tømmes, mens der skrives. Den, der gemmer, skal selv afvise NaN. */
export function NumberInput({ value, onChange, label, disabled, className }: Props) {
  const [text, setText] = useState(String(value));
  useEffect(() => {
    if (!Number.isNaN(value)) setText((cur) => (toNumber(cur) === value ? cur : String(value)));
  }, [value]);
  return (
    <input
      type="text"
      inputMode="numeric"
      aria-label={label}
      disabled={disabled}
      value={text}
      onChange={(e) => {
        setText(e.target.value);
        onChange(toNumber(e.target.value));
      }}
      className={className}
    />
  );
}

export function toNumber(text: string): number {
  return text.trim() === "" ? NaN : Number(text.trim().replace(",", "."));
}
