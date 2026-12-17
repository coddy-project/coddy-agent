import { readFileSync } from "node:fs";
import { expect, test } from "vitest";

const source = (path: string) =>
  readFileSync(new URL(path, import.meta.url), "utf8");

test.each([
  ["./files/FilesView.tsx", "files.title", "workspace-files", true],
  ["./changes/EditsView.tsx", "changes.viewer.title", "edits-of-a-chat", false],
  ["./terminal/TerminalPanel.tsx", "terminal.title", "terminal-window", true],
  [
    "./tasks/BackgroundTasksPanel.tsx",
    "tasks.panelTitle",
    "background-tasks-panel",
    false,
  ],
  [
    "./nav/EnvironmentSwitcher.tsx",
    "env.groupEnvironment",
    "environment-local--remote-server",
    false,
  ],
])(
  "places help immediately after the title in %s",
  (path, title, anchor, newTab) => {
    const text = source(path);
    expect(text).toContain('import { PanelHelp } from "../PanelHelp"');
    const heading = `t("${title}")`;
    const positions = [
      ...text.matchAll(
        /<PanelHelp\s+page="surfaces\/web-ui#[^"]+"(?:\s+newTab|\s+onNavigate=\{closeMenu\})?\s*\/>/g,
      ),
    ];
    const help = positions.find((match) => match[0].includes(`#${anchor}"`));
    expect(help).toBeDefined();
    expect(help![0].includes("newTab")).toBe(newTab);
    expect(text.slice(Math.max(0, help!.index! - 150), help!.index)).toContain(
      heading,
    );
    expect(text.slice(0, help!.index)).toMatch(
      /<\/(?:h2|strong|span|div)>\s*$/,
    );
  },
);

test("terminal head controls do not start a drag or toggle the window", () => {
  const text = source("./terminal/TerminalPanel.tsx");
  expect(text).toContain('closest("button, a")');
  expect(text).toContain('closest?.("button, a")');
});

test("panel help uses one compact glyph in the heading colour inside a larger target", () => {
  const css = source("../styles/components/_panel-help.scss");
  expect(css.match(/\.panel-title-row \{([^}]+)\}/)?.[1]).toContain(
    "gap: 8px;",
  );
  const link = css.match(/\.panel-help \{([^}]+)\}/)?.[1];
  expect(link).toContain("color: inherit;");
  expect(link).toContain("width: 24px;");
  expect(link).toContain("height: 24px;");
  expect(link).not.toMatch(/border:|background:/);
  expect(source("./PanelHelp.tsx")).toMatch(/width="14"\s+height="14"/);
});
