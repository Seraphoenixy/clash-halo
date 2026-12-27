import { useEffect, useRef, type ReactNode } from "react";
import { X, Search } from "lucide-react";
import { useHalo, modes } from "./client";

export function Modal({
  title,
  close,
  children,
  submit,
  label = "确认",
  disabled = false,
}: {
  title: string;
  close: () => void;
  children: ReactNode;
  submit?: () => void;
  label?: string;
  disabled?: boolean;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const el = ref.current!;
    el.showModal();
    return () => el.close();
  }, []);
  const { busy, toast } = useHalo();
  return (
    <dialog
      ref={ref}
      onCancel={close}
      onClick={(e) => {
        if (e.target === ref.current) close();
      }}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          submit?.();
        }}
      >
        <h3 className="flex">
          {title}
          <span className="fill" />
          <button
            type="button"
            className="icon"
            aria-label="关闭"
            onClick={close}
          >
            <X />
          </button>
        </h3>
        {children}
        {toast && (
          <div className="error" role="alert">
            {toast}
          </div>
        )}
        {submit && (
          <div className="flex end">
            <button type="button" onClick={close}>
              取消
            </button>
            <button className="primary" disabled={!!busy || disabled}>
              {label}
            </button>
          </div>
        )}
      </form>
    </dialog>
  );
}
export function Toggle({
  on,
  label,
  change,
  disabled = false,
}: {
  on: boolean;
  label: string;
  change: () => void;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      role="switch"
      className="switch"
      aria-checked={on}
      aria-label={label}
      disabled={disabled}
      onClick={change}
    />
  );
}
export function SearchBar({
  value,
  onChange,
  placeholder,
}: {
  value: string;
  onChange: (s: string) => void;
  placeholder: string;
}) {
  return (
    <div className="search grow">
      <Search />
      <input
        type="search"
        placeholder={placeholder}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
    </div>
  );
}
export function Segments({
  items = modes,
  value,
  select,
}: {
  items?: Record<string, string>;
  value: string;
  select: (s: string) => void;
}) {
  return (
    <div className="segments">
      {Object.entries(items).map(([id, label]) => (
        <button
          key={id}
          className={value === id ? "chosen" : ""}
          aria-pressed={value === id}
          onClick={() => select(id)}
        >
          {label}
        </button>
      ))}
    </div>
  );
}
export function Field({
  title,
  sub,
  children,
}: {
  title: string;
  sub?: string;
  children: ReactNode;
}) {
  return (
    <div className="field">
      <div>
        <b>{title}</b>
        {sub && <p>{sub}</p>}
      </div>
      {children}
    </div>
  );
}
