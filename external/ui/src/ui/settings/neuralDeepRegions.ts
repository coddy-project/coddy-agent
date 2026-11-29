// Mirrors neuralDeepEndpoints in internal/llm/neuraldeep_auth.go.
export const neuralDeepRegions = [
  {
    value: "https://api.neuraldeep.ru/v1",
    hub: "https://hub.neuraldeep.ru",
    labelKey: "neuralDeepApiBase.optionRu",
  },
  {
    value: "https://api.neuraldeep.tech/v1",
    hub: "https://hub.neuraldeep.tech",
    labelKey: "neuralDeepApiBase.optionTech",
  },
] as const;

export function matchNeuralDeepRegion(value: string) {
  const normalized = value.trim().replace(/\/+$/, "").toLowerCase();
  return neuralDeepRegions.find((region) => region.value === normalized);
}
