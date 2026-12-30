import { useEffect } from "react";
import { useRouter } from "next/navigation";

// Renders the page again from the server while something on it still changes. It rests while the tab is hidden.
export function useRefreshWhile(active: boolean) {
  const router = useRouter();
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(() => {
      if (!document.hidden) router.refresh();
    }, 4000);
    return () => window.clearInterval(timer);
  }, [active, router]);
}
