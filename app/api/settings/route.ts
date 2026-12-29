import { getCheckCommands, setCheckCommand } from "@/lib/agent/checks";
import { UserError } from "@/lib/errors";
import { answer, isRepo } from "@/lib/http";

export async function GET() {
  return answer(() => ({ checks: getCheckCommands() }));
}

export async function PATCH(req: Request) {
  const data = await req.json().catch(() => null);
  return answer(() => {
    if (!isRepo(data?.repo) || typeof data.command !== "string" || data.command.length > 500 || /[\r\n\0]/.test(data.command)) throw new UserError("That check command is not valid.");
    setCheckCommand(data.repo, data.command.trim());
    return { checks: getCheckCommands() };
  });
}
