import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { api, ApiError, type Me } from "./api";

interface AuthState {
  me: Me | null;
  loading: boolean;
  login: (email: string, password: string) => Promise<void>;
  logout: () => Promise<void>;
  switchWorkspace: (id: string) => Promise<void>;
  activeWorkspace: () => Me["memberships"][number] | undefined;
}

const Ctx = createContext<AuthState | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [me, setMe] = useState<Me | null>(null);
  const [loading, setLoading] = useState(true);

  const refresh = async () => {
    try {
      setMe(await api.get<Me>("/auth/me"));
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) setMe(null);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    refresh();
  }, []);

  const login = async (email: string, password: string) => {
    await api.post("/auth/login", { email, password });
    await refresh();
  };
  const logout = async () => {
    await api.post("/auth/logout").catch(() => {});
    setMe(null);
  };
  const switchWorkspace = async (id: string) => {
    await api.post("/auth/workspace", { workspace_id: id });
    await refresh();
  };
  const activeWorkspace = () =>
    me?.memberships.find((m) => m.workspace_id === me.active_workspace) ?? me?.memberships[0];

  return (
    <Ctx.Provider value={{ me, loading, login, logout, switchWorkspace, activeWorkspace }}>
      {children}
    </Ctx.Provider>
  );
}

export function useAuth() {
  const v = useContext(Ctx);
  if (!v) throw new Error("useAuth outside provider");
  return v;
}
