export type Product = Readonly<{
  id: string;
  name: string;
  branding: Readonly<{
    logo: string;
    icon: string;
    window_title: string;
    default_theme: string;
  }>;
  defaults: Readonly<{ mode: string; language: string }>;
}>;

export function productOfInfo(info: unknown): Product | undefined {
  const p = (info as { product?: Partial<Product> } | null)?.product;
  if (
    !p ||
    typeof p.id !== "string" ||
    typeof p.name !== "string" ||
    !p.name.trim()
  )
    return;
  const text = (x: unknown) => (typeof x === "string" ? x : "");
  const image = (x: unknown) =>
    typeof x === "string" &&
    /^data:image\/(?:png|svg\+xml);base64,[A-Za-z0-9+/]+=*$/.test(x)
      ? x
      : "";
  return Object.freeze({
    id: p.id,
    name: p.name,
    branding: Object.freeze({
      logo: image(p.branding?.logo),
      icon: image(p.branding?.icon),
      window_title: text(p.branding?.window_title),
      default_theme: text(p.branding?.default_theme),
    }),
    defaults: Object.freeze({
      mode: text(p.defaults?.mode),
      language: text(p.defaults?.language),
    }),
  });
}
