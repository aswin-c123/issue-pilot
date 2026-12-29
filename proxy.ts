import { NextResponse, type NextRequest } from "next/server";

// The app can read private repos, so only pages opened on this PC may use it.
const LOCAL = /^(127\.0\.0\.1|localhost)(:\d+)?$/;

export function proxy(req: NextRequest) {
  const host = req.headers.get("host") ?? "";
  const deny = () => NextResponse.json({ error: "Request blocked." }, { status: 403 });
  if (!LOCAL.test(host)) return deny();
  if (!["GET", "HEAD"].includes(req.method) && req.headers.get("origin") !== `http://${host}`) return deny();
  return NextResponse.next();
}
