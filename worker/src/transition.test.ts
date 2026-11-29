import { describe, expect, it } from "vitest";
import { isIngestPath } from "./index";
import { originDown, passThrough } from "./transition";

const page = (path = "/", method = "GET") => new Request(`https://mybuilds.brendanmanley.com${path}`, { method });
const answer = (status: number, body = "origin") => async () => new Response(body, { status });

describe("passThrough", () => {
  it("returns the origin's answer when mybuilds is up", async () => {
    const res = await passThrough(page("/history"), answer(200, "<html>app</html>"));
    expect(res.status).toBe(200);
    expect(await res.text()).toBe("<html>app</html>");
  });

  it("keeps the app's own 404", async () => {
    const res = await passThrough(page("/releases/nope"), answer(404));
    expect(res.status).toBe(404);
  });

  it.each([502, 503, 504, 521, 530])("shows the transition page for a page load on %i", async (status) => {
    const res = await passThrough(page(), answer(status, "cloudflare error"));
    expect(res.status).toBe(503);
    expect(res.headers.get("content-type")).toContain("text/html");
    expect(res.headers.get("cache-control")).toBe("no-store");
    expect(res.headers.get("retry-after")).toBe("5");
    const html = await res.text();
    expect(html).toContain("mybuilds is updating");
    expect(html).toContain('fetch("/readyz"');
  });

  it("shows the transition page when the origin fetch throws", async () => {
    const res = await passThrough(page(), async () => {
      throw new Error("network");
    });
    expect(res.status).toBe(503);
    expect(await res.text()).toContain("mybuilds is updating");
  });

  it("answers HEAD without a body", async () => {
    const res = await passThrough(page("/", "HEAD"), answer(502));
    expect(res.status).toBe(503);
    expect(res.body).toBeNull();
  });

  it("leaves other methods' errors alone", async () => {
    const res = await passThrough(page("/", "POST"), answer(502, "bad gateway"));
    expect(res.status).toBe(502);
    expect(await res.text()).toBe("bad gateway");
  });
});

describe("originDown", () => {
  it("separates the origin being gone from mybuilds answering", () => {
    expect([500, 501, 505, 519, 531].some(originDown)).toBe(false);
    expect([502, 503, 504, 520, 522, 524, 530].every(originDown)).toBe(true);
  });
});

describe("isIngestPath", () => {
  it("routes the ingestion paths to the queue and pages to the origin", () => {
    expect(isIngestPath("/hooks/github")).toBe(true);
    expect(isIngestPath("/hooks/argocd")).toBe(true);
    expect(isIngestPath("/hooks/unknown")).toBe(true);
    expect(isIngestPath("/api/v1/ci-events")).toBe(true);
    expect(isIngestPath("/")).toBe(false);
    expect(isIngestPath("/history")).toBe(false);
    expect(isIngestPath("/releases/mybuilds/abc/production/1")).toBe(false);
  });
});
