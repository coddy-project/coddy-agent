import { createContext, useContext } from "react";

export type Capability =
  | "shell"
  | "git"
  | "gitCli"
  | "gitHistory"
  | "worktree"
  | "terminal"
  | "acp"
  | "cursor"
  | "pi"
  | "providerLogin"
  | "sessionZip"
  | "projectZip"
  | "hostCredentials"
  | "remoteForward"
  | "attention";
export type CapabilityStatus =
  | "available"
  | "missing"
  | "policy"
  | "forbidden"
  | "unsupported"
  | "unknown";
export type Capabilities = Partial<Record<Capability, CapabilityStatus>> & {
  status?: "loading" | "ready" | "failed" | "legacy";
};

export function capabilitiesOfInfo(info: unknown): Capabilities {
  if (!info || typeof info !== "object" || !("capabilities" in info))
    return { status: "legacy" };
  const value = info.capabilities;
  if (!value || typeof value !== "object" || Array.isArray(value))
    return { status: "legacy" };
  const result: Capabilities = { status: "ready" };
  for (const key of [
    "shell",
    "git",
    "gitCli",
    "gitHistory",
    "worktree",
    "terminal",
    "acp",
    "cursor",
    "pi",
    "providerLogin",
    "sessionZip",
    "projectZip",
    "hostCredentials",
    "remoteForward",
    "attention",
  ] as const) {
    const status = (value as Record<string, unknown>)[key];
    if (
      status === "available" ||
      status === "missing" ||
      status === "policy" ||
      status === "forbidden" ||
      status === "unsupported" ||
      status === "unknown"
    )
      result[key] = status;
  }
  return result;
}

export function capabilityOf(
  caps: Capabilities,
  key: Capability,
): CapabilityStatus {
  return caps[key] ?? "unknown";
}

export function capabilityBlocked(status: CapabilityStatus): boolean {
  return status !== "available" && status !== "unknown";
}

// Older nodes needed the executable for history and only reported gitCli.
export function gitHistoryStatus(caps: Capabilities): CapabilityStatus {
  const git = capabilityOf(caps, "git");
  if (capabilityBlocked(git)) return git;
  return caps.gitHistory ?? capabilityOf(caps, "gitCli");
}

export function worktreeRestriction(
  caps: Capabilities,
  requested: boolean,
): CapabilityStatus | "loading" | "failed" | null {
  if (!requested) return null;
  if (caps.status === "loading" || caps.status === "failed") return caps.status;
  const status = capabilityOf(caps, "worktree");
  return capabilityBlocked(status) ? status : null;
}

export function commandCapability(
  caps: Capabilities,
  kind: "cursor" | "pi" | "acp",
  command: string,
): CapabilityStatus {
  const generic = capabilityOf(caps, "acp");
  if (
    generic === "policy" ||
    generic === "forbidden" ||
    generic === "unsupported"
  )
    return generic;
  const executable = command.trim().split(/\s+/, 1)[0];
  if (kind === "acp" && executable === "pi") kind = "pi";
  if (kind === "acp") return "unknown";
  const status = capabilityOf(caps, kind);
  if (status === "policy" || status === "forbidden" || status === "unsupported")
    return status;
  const preset =
    kind === "cursor"
      ? executable === "agent" || executable === "cursor-agent"
      : executable === "pi";
  return preset ? status : "unknown";
}

export function commandRestriction(
  caps: Capabilities,
  type: string,
  command: string,
) {
  if (type !== "cursor" && type !== "acp") return null;
  if (caps.status === "loading" || caps.status === "failed") return caps.status;
  const status = commandCapability(caps, type, command);
  return capabilityBlocked(status) ? status : null;
}

export const CapabilitiesContext = createContext<Capabilities>({});
export const CapabilitiesRetryContext = createContext<(() => void) | null>(
  null,
);
export function useCapabilities(): Capabilities {
  return useContext(CapabilitiesContext);
}
