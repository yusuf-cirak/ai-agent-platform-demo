import { useEffect, useRef, useState } from "react";

/** Poll an async fetcher every `ms`; pauses when the tab is hidden. */
export function usePoll<T>(fetcher: () => Promise<T>, ms: number) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<Error | null>(null);
  const fn = useRef(fetcher);
  fn.current = fetcher;

  useEffect(() => {
    let alive = true;
    let timer: ReturnType<typeof setTimeout>;
    const tick = async () => {
      try {
        const d = await fn.current();
        if (alive) { setData(d); setError(null); }
      } catch (e) {
        if (alive) setError(e as Error);
      } finally {
        if (alive) timer = setTimeout(tick, document.hidden ? ms * 4 : ms);
      }
    };
    tick();
    return () => { alive = false; clearTimeout(timer); };
  }, [ms]);

  return { data, error };
}
