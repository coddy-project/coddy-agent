export function registerRecommendations(on) {
  on("demo", (facts) => ({
    show:
      facts.targetState === "absent" &&
      facts.changes.uiFiles > 0 &&
      facts.captureSources.includes("browser"),
  }));
}
