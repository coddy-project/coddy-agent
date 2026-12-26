const SHAPES = [
  "rectangle",
  "pill",
  "diamond",
  "parallelogram",
  "circle",
  "predefined-process",
  "document",
  "database",
] as const;

type Shape = (typeof SHAPES)[number];

export function nodeShape(value: string | undefined): Shape {
  return SHAPES.find((shape) => shape === value) ?? "rectangle";
}

function silhouette(
  shape: Exclude<Shape, "rectangle">,
  width: number,
  height: number,
) {
  const left = Math.min(1, width / 4);
  const top = Math.min(1, height / 4);
  const right = width - left;
  const bottom = height - top;
  const cx = width / 2;
  const cy = height / 2;
  const rx = cx - left;
  const ry = cy - top;
  switch (shape) {
    case "pill": {
      const r = Math.min(rx, ry);
      return {
        outer: `M ${left + r} ${top} H ${right - r} A ${r} ${r} 0 0 1 ${right} ${top + r} V ${bottom - r} A ${r} ${r} 0 0 1 ${right - r} ${bottom} H ${left + r} A ${r} ${r} 0 0 1 ${left} ${bottom - r} V ${top + r} A ${r} ${r} 0 0 1 ${left + r} ${top} Z`,
      };
    }
    case "diamond":
      return {
        outer: `M ${cx} ${top} L ${right} ${cy} ${cx} ${bottom} ${left} ${cy} Z`,
      };
    case "parallelogram": {
      const slant = (right - left) * 0.16;
      return {
        outer: `M ${left + slant} ${top} H ${right} L ${right - slant} ${bottom} H ${left} Z`,
      };
    }
    case "circle":
      return {
        outer: `M ${left} ${cy} A ${rx} ${ry} 0 1 1 ${right} ${cy} A ${rx} ${ry} 0 1 1 ${left} ${cy} Z`,
      };
    case "predefined-process": {
      const x = (right - left) * 0.1;
      return {
        outer: `M ${left} ${top} H ${right} V ${bottom} H ${left} Z`,
        detail: `M ${left + x} ${top} V ${bottom} M ${right - x} ${top} V ${bottom}`,
      };
    }
    case "document": {
      const wave = ry * 0.25;
      const y = bottom - wave;
      return {
        outer: `M ${left} ${top} H ${right} V ${y - wave / 2} C ${cx} ${y - wave * 2}, ${cx} ${y + wave * 2}, ${left} ${y + wave / 2} Z`,
      };
    }
    case "database": {
      const cap = ry * 0.24;
      const upper = top + cap;
      const lower = bottom - cap;
      return {
        outer: `M ${left} ${upper} A ${rx} ${cap} 0 0 1 ${right} ${upper} V ${lower} A ${rx} ${cap} 0 0 1 ${left} ${lower} Z`,
        detail: `M ${left} ${upper} A ${rx} ${cap} 0 0 0 ${right} ${upper}`,
      };
    }
  }
}

export function CanvasSilhouette({
  shape,
  width,
  height,
  clipId,
}: {
  shape: Exclude<Shape, "rectangle">;
  width: number;
  height: number;
  clipId: string;
}) {
  const { outer, detail } = silhouette(shape, width, height);
  return (
    <svg
      className="canvas-node-shape"
      viewBox={`0 0 ${width} ${height}`}
      aria-hidden="true"
    >
      <defs>
        <clipPath id={clipId}>
          <path d={outer} />
        </clipPath>
      </defs>
      <path className="canvas-node-shape-outline" d={outer} />
      {detail ? <path className="canvas-node-shape-detail" d={detail} /> : null}
    </svg>
  );
}
