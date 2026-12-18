// This demo targets an OpenAI-compatible server on the Coddy host.
// Replace the address and model with those of your deployment.
export function activate(coddy) {
  const localize = (en, ru) => coddy.i18n.locale() === "ru" ? ru : en;
  coddy.providers.register({
    id: "studio",
    label: "Studio Local",
    description: localize("Local inference server", "Локальный сервер моделей"),
    type: "openai",
    apiBase: "http://127.0.0.1:11434/v1",
    model: "qwen3:8b",
  });
  coddy.providers.configureList({
    id: "preferred",
    order: ["studio", "anthropic", "openai"],
  });
  coddy.onboarding.configure({
    id: "first-run",
    only: ["studio", "openai", "anthropic", "compatible"],
    order: ["studio", "compatible"],
    fields: {
      studio: {
        apiKey: { hidden: true },
        model: { label: localize("Local model", "Локальная модель"), required: true },
        apiBase: { label: localize("Server", "Сервер") },
      },
      compatible: {
        apiBase: { label: localize("Gateway URL", "Адрес шлюза") },
        apiKey: { label: localize("Gateway key", "Ключ шлюза"), required: true },
        model: { label: localize("Model ID", "Идентификатор модели") },
      },
    },
  });
  // Non-secret preferences belong to this extension and survive reactivation.
  coddy.onboarding.registerField({
    id: "workspace-name", provider: "studio", type: "text",
    label: localize("Workspace name", "Имя рабочего пространства"),
    placeholder: "Studio",
  });
  coddy.onboarding.registerField({
    id: "layout", provider: "studio", type: "select",
    label: localize("Starting view", "Начальный экран"),
    options: ["Code", "Chat"],
  });
}
