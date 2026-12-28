import type { CanvasToken } from "./canvasTokens";

export function CanvasTokenChip({
  token,
  onHover,
  onRemove,
  removeLabel,
}: {
  token: CanvasToken;
  onHover: (id: string | null) => void;
  onRemove: (token: CanvasToken) => void;
  removeLabel: string;
}) {
  const prefix = token.literal.slice(0, -1);
  return (
    <span
      className="canvas-token"
      data-testid="canvas-pick"
      data-token-id={token.id}
      title={token.title}
      onMouseEnter={() => onHover(token.id)}
      onMouseLeave={() => onHover(null)}
    >
      {prefix}
      <button
        type="button"
        aria-label={`${removeLabel}: ${prefix.trim().replaceAll("\u00a0", " ")}`}
        onFocus={() => onHover(token.id)}
        onBlur={() => onHover(null)}
        onClick={() => onRemove(token)}
      >
        ×
      </button>
    </span>
  );
}
