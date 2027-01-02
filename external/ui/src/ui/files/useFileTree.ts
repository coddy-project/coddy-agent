import { useState, useSyncExternalStore } from "react";
import {
  serverSnapshotShellStack,
  snapshotShellStack,
  subscribeShellStack,
} from "../shellBreakpoint";

// A desktop sidebar sits beside the content. The mobile tree replaces it,
// so toggling one must not change the other when the viewport resizes.
export function useFileTree(openFolder = false) {
  const narrow = useSyncExternalStore(
    subscribeShellStack,
    snapshotShellStack,
    serverSnapshotShellStack,
  );
  const [sidebar, setSidebar] = useState(true);
  const [mobileTree, setMobileTree] = useState(openFolder);
  const setTree = narrow ? setMobileTree : setSidebar;
  return {
    narrow,
    treeOpen: narrow ? mobileTree : sidebar,
    toggleTree: () => setTree((open) => !open),
    setMobileTree,
  };
}
