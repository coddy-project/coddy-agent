import { useSyncExternalStore } from "react";
import { useExtensions } from "./ExtensionsProvider";
import { initialCatalog } from "./providerCatalog";

const idle = () => () => {};
const empty = () => initialCatalog;

export function useProviderCatalog() {
  const runtime = useExtensions()?.runtime;
  return useSyncExternalStore(
    runtime?.subscribe ?? idle,
    runtime?.providerCatalog?.snapshot ?? empty,
    empty,
  );
}
