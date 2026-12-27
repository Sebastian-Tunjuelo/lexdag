import { createContext, useContext } from "react";
import type { MeOutputBody } from "@/lib/api/client";

export interface WorkspaceContextValue {
  session: MeOutputBody;
  loggingOut: boolean;
  onLogout: () => void;
  clearOrgCache: (prevOrgId: string) => void;
}

const WorkspaceContext = createContext<WorkspaceContextValue | null>(null);

export const WorkspaceProvider = WorkspaceContext.Provider;

export function useWorkspace(): WorkspaceContextValue {
  const ctx = useContext(WorkspaceContext);
  if (!ctx) {
    throw new Error("useWorkspace debe usarse dentro de WorkspaceProvider.");
  }
  return ctx;
}
