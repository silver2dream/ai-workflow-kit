import { useEffect, useId, useState, type ReactNode } from "react";
import { Input } from "@/components/ui/input";
import { listed, useModels, type CatalogCLI } from "@/lib/models";
import { cn } from "@/lib/utils";
import { decimalOf, EFFORT_WORDS, MODELS, numberOf } from "./model";

/** Field is a labelled control, with what it is for and what is wrong with it. */
export function Field({
  label,
  hint,
  error,
  className,
  children,
}: {
  label: ReactNode;
  hint?: ReactNode;
  error?: string;
  className?: string;
  children: (id: string, describedBy: string | undefined) => ReactNode;
}) {
  const id = useId();
  const hintID = hint ? `${id}-hint` : undefined;
  const errorID = error ? `${id}-error` : undefined;
  const describedBy = [hintID, errorID].filter(Boolean).join(" ") || undefined;
  return (
    <div className={cn("grid min-w-0 content-start gap-1", className)}>
      <label htmlFor={id} className="text-[13px] font-bold text-muted-foreground">
        {label}
      </label>
      {children(id, describedBy)}
      {hint && (
        <p id={hintID} className="text-[12.5px] leading-snug text-muted-foreground">
          {hint}
        </p>
      )}
      {error && (
        <p id={errorID} className="text-[12.5px] font-bold text-destructive">
          {error}
        </p>
      )}
    </div>
  );
}

const selectClass = "h-9 w-full min-w-0 rounded-lg border border-input bg-card px-2 text-[14px] outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive";

export function TextField({
  label,
  hint,
  error,
  value,
  onChange,
  placeholder,
  mono,
}: {
  label: ReactNode;
  hint?: ReactNode;
  error?: string;
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  mono?: boolean;
}) {
  return (
    <Field label={label} hint={hint} error={error}>
      {(id, describedBy) => (
        <Input
          id={id}
          value={value}
          placeholder={placeholder}
          aria-invalid={error ? true : undefined}
          aria-describedby={describedBy}
          onChange={(e) => onChange(e.target.value)}
          className={cn("h-9 text-[14px]", mono && "font-mono text-[13px]")}
        />
      )}
    </Field>
  );
}

/** NumberField holds a whole number, or nothing for the default it names. */
export function NumberField({
  label,
  hint,
  error,
  value,
  onChange,
  fallback,
  empty,
  min = 1,
  max,
  unit,
}: {
  label: ReactNode;
  hint?: ReactNode;
  error?: string;
  value: number | null;
  onChange: (value: number | null) => void;
  fallback?: number;
  /** What an empty field means, when it is not a default number ("不限"). */
  empty?: string;
  min?: number;
  max?: number;
  unit?: string;
}) {
  return (
    <Field label={label} hint={hint} error={error}>
      {(id, describedBy) => (
        <div className="flex items-center gap-2">
          <Input
            id={id}
            type="number"
            inputMode="numeric"
            min={min}
            max={max}
            step={1}
            value={value ?? ""}
            placeholder={empty ?? `預設 ${fallback}`}
            aria-invalid={error ? true : undefined}
            aria-describedby={describedBy}
            onChange={(e) => onChange(numberOf(e.target.value))}
            className="h-9 w-32 text-[14px] tnum"
          />
          {unit && <span className="text-[13.5px] text-muted-foreground">{unit}</span>}
        </div>
      )}
    </Field>
  );
}

/** MoneyField holds an amount in dollars, cents and all, or nothing for no limit. */
export function MoneyField(props: { label: ReactNode; hint?: ReactNode; error?: string; value: number | null; onChange: (value: number | null) => void }) {
  return <DecimalField {...props} prefix="US$" empty="不限" step={0.01} />;
}

/**
 * DecimalField holds a number that may have a fraction, or nothing (empty
 * says what that is). What is typed is kept as typed ("1." stays while the
 * rest comes), and taken again from the value when that changes from
 * outside.
 */
export function DecimalField({
  label,
  hint,
  error,
  value,
  onChange,
  prefix,
  unit,
  empty,
  step = 0.1,
}: {
  label: ReactNode;
  hint?: ReactNode;
  error?: string;
  value: number | null;
  onChange: (value: number | null) => void;
  prefix?: string;
  unit?: string;
  /** What an empty field means: "不限", "預設 3". */
  empty: string;
  step?: number;
}) {
  const [text, setText] = useState(value === null ? "" : String(value));
  useEffect(() => {
    if (decimalOf(text) !== value) setText(value === null ? "" : String(value));
    // Only a value from outside is taken again, not what the field just said.
  }, [value]); // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <Field label={label} hint={hint} error={error}>
      {(id, describedBy) => (
        <div className="flex items-center gap-2">
          {prefix && <span className="text-[13.5px] text-muted-foreground">{prefix}</span>}
          <Input
            id={id}
            type="number"
            inputMode="decimal"
            min={0}
            step={step}
            value={text}
            placeholder={empty}
            aria-invalid={error ? true : undefined}
            aria-describedby={describedBy}
            onChange={(e) => {
              setText(e.target.value);
              onChange(decimalOf(e.target.value));
            }}
            className="h-9 w-32 text-[14px] tnum"
          />
          {unit && <span className="text-[13.5px] text-muted-foreground">{unit}</span>}
        </div>
      )}
    </Field>
  );
}

/** ModelSelect picks a model, or the one a value left empty gets (inherit says which). */
export function ModelSelect({ label, hint, value, onChange, inherit }: { label: ReactNode; hint?: ReactNode; value: string; onChange: (value: string) => void; inherit: string }) {
  const known = MODELS.some((m) => m.id === value);
  return (
    <Field label={label} hint={hint}>
      {(id, describedBy) => (
        <select id={id} value={value} aria-describedby={describedBy} onChange={(e) => onChange(e.target.value)} className={selectClass}>
          <option value="">{inherit}</option>
          {MODELS.map((m) => (
            <option key={m.id} value={m.id}>
              {m.label}
            </option>
          ))}
          {value && !known && <option value={value}>{value}</option>}
        </select>
      )}
    </Field>
  );
}

/** CLI_NAMES are the CLIs whose models are picked from their own lists. */
const CLI_NAMES: Record<CatalogCLI, string> = { codex: "Codex", agy: "agy" };

/**
 * CliModelSelect picks a model of a CLI of this computer from the CLI's own list (codex's catalog, agy's list), or the
 * one a value left empty gets. A value the list does not have stays, said so. A list that cannot be read is said, and
 * the model is typed.
 */
export function CliModelSelect({ cli, label, hint, value, onChange, inherit }: { cli: CatalogCLI; label: ReactNode; hint?: ReactNode; value: string; onChange: (value: string) => void; inherit: string }) {
  const { models, error } = useModels();
  const catalog = models?.[cli];
  const failed = error ?? catalog?.error;
  if (failed) {
    return (
      <TextField
        label={label}
        mono
        value={value}
        placeholder={inherit}
        onChange={onChange}
        hint={`讀不到 ${CLI_NAMES[cli]} 的模型清單（${failed}），先照它的名稱打字。`}
      />
    );
  }
  const shown = listed(catalog);
  const known = (catalog?.models ?? []).some((m) => m.id === value);
  return (
    <Field label={label} hint={hint}>
      {(id, describedBy) => (
        <select id={id} value={value} disabled={!catalog} aria-describedby={describedBy} onChange={(e) => onChange(e.target.value)} className={selectClass} data-cli-models={cli}>
          <option value="">{catalog ? inherit : `讀取 ${CLI_NAMES[cli]} 的模型清單中…`}</option>
          {shown.map((m) => (
            <option key={m.id} value={m.id} title={m.description}>
              {m.name === m.id ? m.id : `${m.name}（${m.id}）`}
            </option>
          ))}
          {value && known && !shown.some((m) => m.id === value) && <option value={value}>{value}（{CLI_NAMES[cli]} 不放在清單上）</option>}
          {value && catalog && !known && <option value={value}>{value}（不在清單上）</option>}
        </select>
      )}
    </Field>
  );
}

/** EffortSelect picks how hard a model thinks, or the one a value left empty gets. */
export function EffortSelect({
  label,
  hint,
  error,
  value,
  onChange,
  inherit,
  efforts,
}: {
  label: ReactNode;
  hint?: ReactNode;
  error?: string;
  value: string;
  onChange: (value: string) => void;
  inherit: string;
  efforts: string[];
}) {
  return (
    <Field label={label} hint={hint} error={error}>
      {(id, describedBy) => (
        <select id={id} value={value} aria-invalid={error ? true : undefined} aria-describedby={describedBy} onChange={(e) => onChange(e.target.value)} className={selectClass}>
          <option value="">{inherit}</option>
          {efforts.map((e) => (
            <option key={e} value={e}>
              {EFFORT_WORDS[e] ?? e}（{e}）
            </option>
          ))}
          {value && !efforts.includes(value) && <option value={value}>{value}</option>}
        </select>
      )}
    </Field>
  );
}

/**
 * LinesField edits a list a line each: paths or hosts. The lines are kept as typed; the server trims them and leaves
 * the empty ones out.
 */
export function LinesField({
  label,
  hint,
  error,
  lines,
  onChange,
  placeholder,
}: {
  label: ReactNode;
  hint?: ReactNode;
  error?: string;
  lines: string[];
  onChange: (lines: string[]) => void;
  placeholder?: string;
}) {
  return (
    <Field label={label} hint={hint} error={error}>
      {(id, describedBy) => (
        <textarea
          id={id}
          rows={Math.min(8, Math.max(3, lines.length + 1))}
          value={lines.join("\n")}
          placeholder={placeholder}
          spellCheck={false}
          aria-invalid={error ? true : undefined}
          aria-describedby={describedBy}
          onChange={(e) => onChange(e.target.value === "" ? [] : e.target.value.split("\n"))}
          className="min-h-20 w-full min-w-0 rounded-lg border border-input bg-card px-2.5 py-2 font-mono text-[13.5px] outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 aria-invalid:border-destructive"
        />
      )}
    </Field>
  );
}

/** TextAreaField edits a text of several lines, with how long it is of how long it may be. */
export function TextAreaField({
  label,
  hint,
  error,
  value,
  onChange,
  placeholder,
  max,
}: {
  label: ReactNode;
  hint?: ReactNode;
  error?: string;
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  max: number;
}) {
  const length = [...value.replace(/\r\n/g, "\n").trim()].length;
  return (
    <Field label={label} hint={hint} error={error}>
      {(id, describedBy) => (
        <>
          <textarea
            id={id}
            rows={5}
            value={value}
            placeholder={placeholder}
            aria-invalid={error ? true : undefined}
            aria-describedby={describedBy}
            onChange={(e) => onChange(e.target.value)}
            className="min-h-28 w-full min-w-0 rounded-lg border border-input bg-card px-2.5 py-2 text-[14px] leading-relaxed outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 aria-invalid:border-destructive"
          />
          <span className={cn("justify-self-end text-[12px] tnum", length > max ? "font-bold text-destructive" : "text-muted-foreground")} data-length={length}>
            {length} / {max} 字
          </span>
        </>
      )}
    </Field>
  );
}

export function SelectField({
  label,
  hint,
  error,
  value,
  onChange,
  options,
}: {
  label: ReactNode;
  hint?: ReactNode;
  error?: string;
  value: string;
  onChange: (value: string) => void;
  options: { value: string; label: string }[];
}) {
  return (
    <Field label={label} hint={hint} error={error}>
      {(id, describedBy) => (
        <select id={id} value={value} aria-invalid={error ? true : undefined} aria-describedby={describedBy} onChange={(e) => onChange(e.target.value)} className={selectClass}>
          {options.map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))}
        </select>
      )}
    </Field>
  );
}
