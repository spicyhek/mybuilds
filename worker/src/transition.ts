// The page shown instead of Cloudflare's error page while mybuilds restarts.
// The Deployment is Recreate (one SQLite writer), so a rollout leaves about
// ten seconds with no pod behind the tunnel. The Worker's page routes
// (wrangler.toml) pass each request through to mybuilds; when the origin
// cannot answer, a page load gets this page, which waits for /readyz and
// reloads. Nothing else on the hostname goes through the Worker.

/** Sends a request on to the origin: the tunnel, in production. */
export type Origin = (request: Request) => Promise<Response>;

/**
 * Statuses that mean the origin is not there, not that mybuilds answered:
 * cloudflared's 502 when the Service has no ready pod, 503 and 504, and
 * Cloudflare's own 52x and 530 when the tunnel itself is unreachable.
 */
export function originDown(status: number): boolean {
  return status === 502 || status === 503 || status === 504 || (status >= 520 && status <= 530);
}

export async function passThrough(request: Request, origin: Origin): Promise<Response> {
  let res: Response | null = null;
  try {
    res = await origin(request);
  } catch (e) {
    console.error(JSON.stringify({ transition: "origin fetch failed", error: String(e) }));
  }
  if (res && !originDown(res.status)) return res;
  if (request.method !== "GET" && request.method !== "HEAD") {
    return res ?? new Response("origin unavailable", { status: 502 });
  }
  return transitionPage(request.method);
}

export function transitionPage(method = "GET"): Response {
  return new Response(method === "HEAD" ? null : PAGE, {
    status: 503,
    headers: {
      "content-type": "text/html; charset=utf-8",
      "cache-control": "no-store",
      "retry-after": "5",
    },
  });
}

// Self-contained: no requests but /readyz, which is the app's own readiness
// check and goes through the tunnel, not this Worker.
const PAGE = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<title>Updating · mybuilds</title>
<noscript><meta http-equiv="refresh" content="5"></noscript>
<style>
  :root { --bg: #f7f7f8; --surface: #ffffff; --border: #e4e4e7; --text: #1d1d1f; --muted: #5c5f66; --accent: #f6821f; color-scheme: light dark; }
  @media (prefers-color-scheme: dark) {
    :root { --bg: #0e0e10; --surface: #18181b; --border: #2b2b30; --text: #ececef; --muted: #a1a1aa; }
  }
  * { box-sizing: border-box; }
  body { margin: 0; min-height: 100vh; display: grid; place-items: center; padding: 16px; background: var(--bg); color: var(--text);
    font: 15px/1.5 ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; }
  .card { width: 100%; max-width: 420px; background: var(--surface); border: 1px solid var(--border); border-radius: 12px; padding: 28px 24px; text-align: center; }
  .spinner { width: 28px; height: 28px; margin: 0 auto 16px; border-radius: 50%; border: 3px solid var(--border); border-top-color: var(--accent); animation: spin .9s linear infinite; }
  h1 { font-size: 17px; font-weight: 600; margin: 0 0 6px; }
  p { margin: 0; color: var(--muted); }
  @keyframes spin { to { transform: rotate(360deg); } }
  @media (prefers-reduced-motion: reduce) { .spinner { animation-duration: 3s; } }
</style>
</head>
<body>
<main class="card" role="status" aria-live="polite">
  <div class="spinner" aria-hidden="true"></div>
  <h1>mybuilds is updating</h1>
  <p id="msg">A new release is rolling out. This page reloads as soon as it is back, usually within a few seconds.</p>
</main>
<script>
(function () {
  var started = Date.now();
  var delay = 1000;
  function check() {
    fetch("/readyz", { cache: "no-store" }).then(function (r) {
      if (r.ok) { location.reload(); return; }
      later();
    }, later);
  }
  function later() {
    if (Date.now() - started > 60000) {
      document.getElementById("msg").textContent = "This is taking longer than usual. Still checking, and the page reloads once mybuilds is back.";
      delay = Math.min(delay * 2, 10000);
    }
    setTimeout(check, delay);
  }
  setTimeout(check, delay);
})();
</script>
</body>
</html>
`;
