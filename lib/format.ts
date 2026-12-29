const formatter = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", year: "numeric" });

export const formatDate = (iso: string) => formatter.format(new Date(iso));
export const formatTime = (ms: number) => new Date(ms).toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit" });
/** "owner/repo" becomes "repo" */
export const shortName = (repo: string) => repo.split("/")[1];
