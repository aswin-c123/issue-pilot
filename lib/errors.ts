/** An error whose message is written for the person using the app. */
export class UserError extends Error {
  readonly status: number; // HTTP status to answer with
  constructor(message: string, status = 400) {
    super(message);
    this.status = status;
  }
}
