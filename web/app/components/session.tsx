"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { api, ApiError, type Account } from "@/lib/api";

/** Sesión obligatoria: sin sesión manda a /login?next=<aquí> y vuelve después. */
export function useSession() {
  const router = useRouter();
  const [account, setAccount] = useState<Account | null>(null);
  const [error, setError] = useState<unknown>(null);

  const toLogin = useCallback(() => {
    const here = window.location.pathname + window.location.search;
    router.replace(`/login/?next=${encodeURIComponent(here)}`);
  }, [router]);

  const load = useCallback(async () => {
    setError(null);
    try {
      setAccount((await api.me()).account);
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) toLogin();
      else setError(e);
    }
  }, [toLogin]);
  useEffect(() => { load(); }, [load]);

  /** Para los pedidos de la página: si la sesión venció a mitad de camino, vuelve a /login. */
  const guard = useCallback((e: unknown): boolean => {
    if (e instanceof ApiError && e.status === 401) { toLogin(); return true; }
    return false;
  }, [toLogin]);

  return { account, error, retry: load, guard };
}
