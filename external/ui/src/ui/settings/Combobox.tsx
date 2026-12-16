import {
  type KeyboardEvent,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useT } from "../i18n/I18nProvider";
import { Chevron } from "../components/Chevron";

export type ComboOption = { value: string; label?: string };

/**
 * Combobox is an editable select: a text input the user can type into freely,
 * with a filterable dropdown of suggestions. Focusing or clicking the caret shows
 * all options; typing filters them. Any typed value is kept (free text), so it
 * doubles as a plain input when no option matches. Used for every settings field
 * that used to be a plain <select> (schema enums, provider, model ids).
 */
export function Combobox(props: {
  value: string;
  onChange: (v: string) => void;
  options: ComboOption[];
  placeholder?: string | undefined;
  ariaLabel?: string | undefined;
  testid?: string | undefined;
  disabled?: boolean | undefined;
  invalid?: boolean;
  describedBy?: string | undefined;
  /** Only listed values may be selected; display their labels in the field. */
  selectOnly?: boolean;
  /** Let options take space inside a scrolling panel instead of overlapping it. */
  inlineOptions?: boolean;
}) {
  const { value, onChange, options, placeholder, ariaLabel, testid, disabled } =
    props;
  const { t } = useT();
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState(false);
  const [highlight, setHighlight] = useState(-1);
  const rootRef = useRef<HTMLDivElement>(null);

  const filtered = useMemo(() => {
    if (!typed) {
      return options;
    }
    const q = value.trim().toLowerCase();
    if (!q) {
      return options;
    }
    return options.filter(
      (o) =>
        o.value.toLowerCase().includes(q) ||
        (o.label ? o.label.toLowerCase().includes(q) : false),
    );
  }, [options, value, typed]);

  useEffect(() => {
    if (!open) {
      return;
    }
    const onDoc = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    // An inline list changes the panel's height. Dismiss after the outside
    // control receives its click, so it cannot move between down and up.
    const event = props.inlineOptions ? "click" : "mousedown";
    document.addEventListener(event, onDoc);
    return () => document.removeEventListener(event, onDoc);
  }, [open, props.inlineOptions]);

  const pick = (o: ComboOption) => {
    onChange(o.value);
    setTyped(false);
    setOpen(false);
    setHighlight(-1);
  };

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      if (!open) {
        setOpen(true);
        setTyped(false);
        return;
      }
      setHighlight((h) => Math.min(h + 1, filtered.length - 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setHighlight((h) => Math.max(h - 1, 0));
    } else if (
      props.selectOnly &&
      !open &&
      (e.key === "Enter" || e.key === " ")
    ) {
      e.preventDefault();
      setOpen(true);
    } else if (e.key === "Enter") {
      if (open && highlight >= 0 && highlight < filtered.length) {
        e.preventDefault();
        pick(filtered[highlight]!);
      }
    } else if (e.key === "Escape") {
      // Folding a list on screen is this Escape's step; with none showing the
      // key is left to the drawer (nav/railEscape.ts).
      if (open && filtered.length > 0) {
        e.preventDefault();
      }
      setOpen(false);
    }
  };

  return (
    <div
      className={`settings-combobox${props.inlineOptions ? " settings-combobox--inline" : ""}`}
      ref={rootRef}
    >
      <input
        className="settings-input settings-combobox-input"
        type="text"
        role="combobox"
        aria-expanded={open}
        aria-autocomplete={props.selectOnly ? "none" : "list"}
        readOnly={props.selectOnly}
        aria-label={ariaLabel}
        aria-invalid={props.invalid || undefined}
        aria-describedby={props.describedBy}
        data-testid={testid}
        value={
          props.selectOnly
            ? (options.find((o) => o.value === value)?.label ?? value)
            : value
        }
        placeholder={placeholder}
        disabled={disabled}
        onChange={(e) => {
          if (props.selectOnly) return;
          onChange(e.target.value);
          setTyped(true);
          setOpen(true);
          setHighlight(-1);
        }}
        onFocus={() => {
          setTyped(false);
          setOpen(true);
        }}
        onClick={props.selectOnly ? () => setOpen(true) : undefined}
        onBlur={props.selectOnly ? () => setOpen(false) : undefined}
        onKeyDown={onKeyDown}
      />
      <button
        type="button"
        className="settings-combobox-toggle"
        tabIndex={-1}
        aria-label={t("settings.combobox.toggleAria")}
        disabled={disabled}
        onMouseDown={(e) => {
          e.preventDefault();
          setTyped(false);
          setOpen((o) => !o);
        }}
      >
        <Chevron pointing="down" open={open} />
      </button>
      {open && filtered.length > 0 ? (
        <ul className="settings-combobox-list" role="listbox">
          {filtered.map((o, i) => (
            <li
              key={o.value}
              role="option"
              aria-selected={o.value === value}
              className={`settings-combobox-option${i === highlight ? " is-highlight" : ""}${
                o.value === value ? " is-current" : ""
              }`}
              onMouseDown={(e) => {
                e.preventDefault();
                pick(o);
              }}
              onMouseEnter={() => setHighlight(i)}
            >
              {o.label || o.value}
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}
