import { FolderIcon, PlusIcon } from "../chat/workspaceIcons";
import type { SlotIcon } from "./slots";

const paths = {
  pin: "M9 3h6l-1 7 4 4v1H6v-1l4-4z M12 15v6",
  code: "m7 7-5 5 5 5m10-10 5 5-5 5M14 4l-4 16",
  chat: "M21 11.5a9 9 0 0 1-13.2 8L3 21l1.5-4.8A9 9 0 1 1 21 11.5Z",
  panel: "M3 5h18v14H3z M15 5v14",
  tasks: "m3 6 2 2 4-5m3 3h9M3 13l2 2 4-5m3 3h9M3 20h18",
  terminal: "M2 4h20v16H2z m4 5 3 3-3 3m6 0h5",
  changes: "M4 3h16v18H4z M8 8h8m-4-3v6m-4 5h8",
  file: "M5 2h9l5 5v15H5z M13 2v6h6M9 13h6m-6 4h6",
  refresh: "M20 10a8 8 0 1 0-1 7M20 4v6h-6",
  close: "M6 6l12 12M6 18 18 6",
  settings:
    "M4 6h5m4 0h7M4 12h10m4 0h2M4 18h3m4 0h9M9 4v4h4V4zM14 10v4h4v-4zM7 16v4h4v-4z",
  history: "M3 12a9 9 0 1 0 2-6L3 8M3 3v5h5m4-1v6l4 2",
};
export function SlotGlyph({ name }: { name: SlotIcon }) {
  if (name === "folder") return <FolderIcon />;
  if (name === "plus") return <PlusIcon />;
  return (
    <svg
      aria-hidden="true"
      width="15"
      height="15"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.7"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d={paths[name]} />
    </svg>
  );
}
