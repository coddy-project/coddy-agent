import { useT } from "../i18n/I18nProvider";
import { PRESET_COLORS } from "./jsonCanvas";

const options = {
  shape: [
    "rectangle",
    "pill",
    "diamond",
    "parallelogram",
    "circle",
    "predefined-process",
    "document",
    "database",
  ],
  textAlign: ["left", "center", "right"],
  border: ["solid", "dashed", "dotted", "invisible"],
  path: ["solid", "long-dashed", "short-dashed", "dotted"],
  arrow: [
    "triangle",
    "triangle-outline",
    "thin-triangle",
    "halved-triangle",
    "diamond",
    "diamond-outline",
    "circle",
    "circle-outline",
    "blunt",
  ],
};
export function CanvasStylePicker({
  type,
  attributes,
  change,
}: {
  type: "frame" | "edge" | "group" | "node";
  attributes: Record<string, string> | undefined;
  change: (value: string | null, attr?: string) => void;
}) {
  const { t } = useT();
  const fields: (keyof typeof options)[] =
    type === "edge"
      ? ["path", "arrow"]
      : type === "node"
        ? ["shape", "textAlign", "border"]
        : type === "group"
          ? ["border"]
          : [];
  return (
    <>
      <div className="canvas-edit-colors">
        {Object.entries(PRESET_COLORS).map(([v, c]) => (
          <button
            type="button"
            key={v}
            title={c}
            aria-label={c}
            style={{ backgroundColor: c }}
            onClick={() => change(v)}
          />
        ))}
      </div>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          change(String(new FormData(e.currentTarget).get("color")));
        }}
      >
        <input
          required
          name="color"
          aria-label={t("canvas.edit.hex")}
          placeholder="#336699"
          pattern="#[a-fA-F0-9]{3}([a-fA-F0-9]{3})?"
        />
        <button type="submit">{t("canvas.edit.apply")}</button>
      </form>
      <button type="button" onClick={() => change(null)}>
        {t("canvas.edit.clearColor")}
      </button>
      {fields.map((k) => (
        <label key={k}>
          {t(`canvas.edit.${k}`)}
          <select
            value={attributes?.[k] ?? ""}
            onChange={(e) => change(e.target.value || null, k)}
          >
            <option value="">{t("canvas.edit.default")}</option>
            {options[k].map((v) => (
              <option key={v} value={v}>
                {t(`canvas.edit.${v}`)}
              </option>
            ))}
          </select>
        </label>
      ))}
    </>
  );
}
