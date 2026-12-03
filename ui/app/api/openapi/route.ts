import { readFile } from "node:fs/promises";
import { resolve } from "node:path";

export async function GET() {
  try {
    const document = await readFile(resolve(process.cwd(), "../docs/openapi.json"), "utf8");
    return new Response(document, { headers: { "content-type": "application/json", "cache-control": "no-store" } });
  } catch {
    return Response.json({ error: "API reference is unavailable." }, { status: 404 });
  }
}
