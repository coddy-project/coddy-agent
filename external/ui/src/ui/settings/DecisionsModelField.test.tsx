import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { DecisionsModelField } from "./DecisionsModelField";

const texts = {
  primary: "Supports decisions",
  second: "Decisions protocol",
  third: "Decisions only",
};

afterEach(cleanup);

test("detected decisions are shown without writing an override", () => {
  const onChange = vi.fn();
  render(
    <DecisionsModelField
      value={undefined}
      inferred={{ enable: true, api: "systemone", only: true }}
      onChange={onChange}
      texts={texts}
    />,
  );
  const group = screen.getByRole("group", { name: /Decisions API/ });
  expect(group.tagName).toBe("FIELDSET");
  expect(group).toHaveClass("settings-fieldset");
  for (const role of ["switch", "combobox"]) {
    for (const element of screen.getAllByRole(role))
      expect(group).toContainElement(element);
  }
  expect(group).not.toHaveTextContent("Detected automatically");
  expect(screen.getByRole("switch", { name: texts.primary })).toBeChecked();
  expect(screen.getByRole("combobox", { name: texts.second })).toHaveValue("");
  expect(within(group).getAllByRole("switch")).toHaveLength(2);
  expect(within(group).queryByRole("status")).toBeNull();
  expect(onChange).not.toHaveBeenCalled();
  fireEvent.change(screen.getByRole("combobox", { name: texts.second }), {
    target: { value: "decisions" },
  });
  expect(onChange).toHaveBeenLastCalledWith({
    enable: true,
    api: "decisions",
    only: true,
  });
  fireEvent.click(screen.getByRole("switch", { name: texts.primary }));
  expect(onChange).toHaveBeenLastCalledWith({ enable: false, only: true });
});

test("manual decisions settings end with the role switch", () => {
  const onChange = vi.fn();
  render(
    <DecisionsModelField
      value={{ enable: true, api: "decisions" }}
      inferred={undefined}
      onChange={onChange}
      texts={texts}
    />,
  );
  const group = screen.getByRole("group", { name: /Decisions API/ });
  expect(group).not.toHaveTextContent(
    /Set manually|compatibility|saved provider/i,
  );
  expect(
    within(group).queryByRole("button", { name: /reset|test/i }),
  ).toBeNull();
  expect(within(group).queryByRole("status")).toBeNull();
  const protocol = within(group).getByRole("combobox", { name: texts.second });
  fireEvent.change(protocol, { target: { value: "" } });
  expect(onChange).toHaveBeenLastCalledWith({ enable: true });
});
