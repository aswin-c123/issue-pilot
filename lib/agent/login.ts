/**
 * How the agent signs in to Claude. A subscription token (your own Pro or Max plan) is used first,
 * so you are never billed by surprise. Only one of the two is ever passed on.
 */
export function claudeLogin(): { CLAUDE_CODE_OAUTH_TOKEN: string } | { ANTHROPIC_API_KEY: string } | null {
  const token = process.env.CLAUDE_CODE_OAUTH_TOKEN?.trim();
  if (token) return { CLAUDE_CODE_OAUTH_TOKEN: token };
  const key = process.env.ANTHROPIC_API_KEY?.trim();
  return key ? { ANTHROPIC_API_KEY: key } : null;
}
