package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type Run struct {
	ID          string
	UserID      int64
	RepoID      int64
	Repo        string
	Number      int
	Title       string
	Status      string
	Auto        bool
	Detail      string
	Step        int
	Log         []string
	Message     string
	Plan        string
	Diff        string
	Cost        float64
	Checks      string
	CheckOutput string
	PRNumber    int
	PRURL       string
	PRSha       string
	SessionID   string
	Cancel      bool
	CreatedAt   time.Time
	StartedAt   *time.Time
	Position    int // place in the queue, from 1; 0 when not waiting
}

func (r Run) IssueID() string { return fmt.Sprintf("%s#%d", r.Repo, r.Number) }

// MarshalJSON gives the browser the shape in lib/types.ts, without our private fields.
func (r Run) MarshalJSON() ([]byte, error) {
	out := map[string]any{
		"id": r.ID, "issueId": r.IssueID(), "repo": r.Repo, "number": r.Number, "title": r.Title, "status": r.Status, "auto": r.Auto,
		"step": r.Step, "log": append([]string{}, r.Log...), "message": r.Message, "plan": r.Plan, "diff": r.Diff, "cost": r.Cost,
		"createdAt": r.CreatedAt, "startedAt": r.StartedAt, "position": r.Position, "stopping": r.Cancel && r.Status == "running",
	}
	if r.Checks != "" {
		out["checks"], out["checkOutput"] = r.Checks, r.CheckOutput
	}
	if r.PRNumber != 0 {
		out["pr"] = map[string]any{"number": r.PRNumber, "url": r.PRURL, "sha": r.PRSha}
	}
	return json.Marshal(out)
}

const runColumns = `r.id::text, r.user_id, r.repo_id, r.repo, r.number, r.title, r.status, r.auto, r.detail, r.step, r.log, r.message, r.plan, r.diff,
	r.cost::float8, r.checks, r.check_output, r.pr_number, r.pr_url, r.pr_sha, r.session_id, r.cancel, r.created_at, r.started_at,
	case when r.status='queued' then (select count(*) from runs q where q.status='queued' and (q.queued_at, q.id) <= (r.queued_at, r.id)) else 0 end::int as position`

func (s *Store) Runs(ctx context.Context, userID int64) ([]Run, error) {
	runs, err := many[Run](ctx, s.db, `select `+runColumns+` from runs r where r.user_id=$1 order by r.created_at desc limit 200`, userID)
	// Browsers ask for this list every few seconds, and show the code only for the newest run of an issue.
	newest := map[string]bool{}
	for i := range runs {
		if id := runs[i].IssueID(); newest[id] {
			runs[i].Diff, runs[i].CheckOutput = "", ""
		} else {
			newest[id] = true
		}
	}
	return runs, err
}

func (s *Store) Run(ctx context.Context, userID int64, id string) (Run, error) {
	r, found, err := one[Run](ctx, s.db, `select `+runColumns+` from runs r where r.user_id=$1 and r.id::text=$2`, userID, id)
	if err == nil && !found {
		err = Refuse(404, "That run was not found.")
	}
	return r, err
}

type NewRun struct {
	Repo   Repo
	Number int
	Title  string
	Detail string
	Auto   bool
}

// ErrSkip means an automatic run should not start. This is normal, not a failure.
type ErrSkip struct{ Reason string }

func (e ErrSkip) Error() string { return e.Reason }

const SkipDailyLimit = "daily limit"

// CreateRun checks every rule and saves the run in one locked step, so two requests at the same moment cannot both pass a limit.
func (s *Store) CreateRun(ctx context.Context, n NewRun) (run Run, err error) {
	err = s.locked(ctx, func(tx pgx.Tx) error {
		set, err := settings(ctx, tx)
		if err != nil {
			return err
		}
		if n.Auto {
			var repoAuto, seen bool
			var today int
			err := tx.QueryRow(ctx, `select (select auto and active from repos where id=$1),
				exists(select 1 from runs where repo_id=$1 and number=$2),
				(select count(*) from runs where repo_id=$1 and auto and created_at >= date_trunc('day', now()))`, n.Repo.ID, n.Number).Scan(&repoAuto, &seen, &today)
			switch {
			case err != nil:
				return err
			case !set.Auto || !repoAuto:
				return ErrSkip{"automatic runs are off"}
			case seen:
				return ErrSkip{"the agent already worked on this issue"}
			case today >= n.Repo.MaxPerDay:
				return ErrSkip{SkipDailyLimit}
			}
		}
		// Runs that have not finished count with the full amount they may still spend.
		var mine, all, limit float64
		err = tx.QueryRow(ctx, `with c as (select user_id, case when status in ('queued','running') then greatest(cost, $2::numeric) else cost end as cost
				from runs where created_at >= date_trunc('month', now()))
			select coalesce(sum(cost) filter (where user_id=$1), 0)::float8, coalesce(sum(cost), 0)::float8,
				(select monthly_limit::float8 from users where id=$1) from c`, n.Repo.UserID, set.RunLimit).Scan(&mine, &all, &limit)
		if err != nil {
			return err
		}
		if mine+set.RunLimit > limit {
			return Refuse(402, "This run could pass your monthly limit of $%.2f. Runs that are still working count with their full $%.2f.", limit, set.RunLimit)
		}
		if all+set.RunLimit > set.MonthLimit {
			return Refuse(402, "This run could pass the monthly limit for everyone. Ask your admin to raise it.")
		}
		run, _, err = one[Run](ctx, tx, `insert into runs as r (user_id, repo_id, repo, number, title, detail, auto) values ($1,$2,$3,$4,$5,$6,$7) returning `+runColumns,
			n.Repo.UserID, n.Repo.ID, n.Repo.Name, n.Number, n.Title, n.Detail, n.Auto)
		if err != nil {
			return err
		}
		run, _, err = one[Run](ctx, tx, `select `+runColumns+` from runs r where r.id::text=$1`, run.ID) // now with its place in the queue
		return err
	})
	if isDuplicate(err) {
		return run, Refuse(409, "This issue is already in the queue, being worked on, or waiting for you to merge.")
	}
	return run, err
}

// Claim gives a run to one worker. It fails if another live worker has it, so a job that arrives twice runs once.
func (s *Store) Claim(ctx context.Context, id, worker string, stale time.Duration) (Run, bool, error) {
	return one[Run](ctx, s.db, `update runs r set status='running', worker=$2, beat_at=now(), started_at=case when r.status='queued' then now() else r.started_at end
		where r.id::text=$1 and (r.status='queued' or (r.status='running' and (r.beat_at is null or r.beat_at < now() - make_interval(secs => $3))))
		returning `+runColumns, id, worker, stale.Seconds())
}

// Unfinished lists runs that should be in the queue: waiting ones, and ones whose worker disappeared.
func (s *Store) Unfinished(ctx context.Context, stale time.Duration) ([]string, error) {
	rows, err := s.db.Query(ctx, `select id::text from runs where status='queued'
		or (status='running' and (beat_at is null or beat_at < now() - make_interval(secs => $1))) order by queued_at, id`, stale.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Beat says "still working". held is false when this worker no longer owns the run.
func (s *Store) Beat(ctx context.Context, id, worker string) (cancel, held bool, err error) {
	err = s.db.QueryRow(ctx, `update runs set beat_at=now() where id::text=$1 and worker=$2 and status='running' returning cancel`, id, worker).Scan(&cancel)
	if err == pgx.ErrNoRows {
		return false, false, nil
	}
	return cancel, err == nil, err
}

// Release lets another worker continue this run at once. Used when the server shuts down.
func (s *Store) Release(ctx context.Context, id, worker string) error {
	_, err := s.db.Exec(ctx, `update runs set beat_at=null where id::text=$1 and worker=$2 and status='running'`, id, worker)
	return err
}

// Save writes the run's progress, but only if this worker still owns it.
func (s *Store) Save(ctx context.Context, r Run, worker string) (bool, error) {
	if len(r.Log) > 200 {
		r.Log = r.Log[len(r.Log)-200:]
	}
	tag, err := s.db.Exec(ctx, `update runs set status=$3, title=$4, step=$5, log=$6, message=$7, plan=$8, diff=$9, cost=$10, checks=$11, check_output=$12,
		pr_at=case when $13::int > 0 then coalesce(pr_at, now()) end, pr_number=$13, pr_url=$14, pr_sha=$15, session_id=$16
		where id::text=$1 and worker=$2 and status='running'`,
		r.ID, worker, r.Status, r.Title, r.Step, append([]string{}, r.Log...), r.Message, r.Plan, r.Diff, r.Cost, r.Checks, r.CheckOutput, r.PRNumber, r.PRURL, r.PRSha, r.SessionID)
	return tag.RowsAffected() == 1, err
}

// Stop removes a waiting run at once, or asks the worker of a running one to stop.
func (s *Store) Stop(ctx context.Context, userID int64, id string) error {
	tag, err := s.db.Exec(ctx, `update runs set cancel=true,
		message=case when status='queued' then 'You removed this from the queue.' else 'Stopping. This can take a few seconds.' end,
		status=case when status='queued' then 'stopped' else status end
		where user_id=$1 and id::text=$2 and status in ('queued','running')`, userID, id)
	if err == nil && tag.RowsAffected() == 0 {
		return Refuse(409, "That run has already ended.")
	}
	return err
}

// Change moves a run from one status to another. It fails if the run is not in the expected status any more.
func (s *Store) Change(ctx context.Context, userID int64, id, from, to, message string) error {
	tag, err := s.db.Exec(ctx, `update runs r set status=$4, message=case when $5='' then message else $5 end, step=case when $4='merged' then 6 else step end,
		diff=case when $4='discarded' and $3='fixed' then '' else diff end, log=case when $4='merged' then log || 'The pull request was merged'::text else log end,
		queued_at=case when $4='queued' then now() else queued_at end, cancel=false
		where user_id=$1 and id::text=$2 and status=$3
		and ($3<>'fixed' or $4='discarded' or not exists (select 1 from runs n where n.repo_id=r.repo_id and n.number=r.number and n.created_at > r.created_at))`,
		userID, id, from, to, message)
	if isDuplicate(err) || (err == nil && tag.RowsAffected() == 0) {
		return Refuse(409, "That is not possible for this run any more.")
	}
	return err
}

// BeginMerge lets one merge through at a time, so a double click merges once.
func (s *Store) BeginMerge(ctx context.Context, userID int64, id string) error {
	tag, err := s.db.Exec(ctx, `update runs set merging_at=now() where user_id=$1 and id::text=$2 and status='review'
		and (merging_at is null or merging_at < now() - interval '1 minute')`, userID, id)
	if err == nil && tag.RowsAffected() == 0 {
		return Refuse(409, "Already merging, or that run is not waiting for a merge any more.")
	}
	return err
}

func (s *Store) EndMerge(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, `update runs set merging_at=null where id::text=$1`, id)
	return err
}

// RunByPR finds the run waiting on a pull request that changed on GitHub.
func (s *Store) RunByPR(ctx context.Context, repoID int64, pr int) (Run, bool, error) {
	return one[Run](ctx, s.db, `select `+runColumns+` from runs r where r.repo_id=$1 and r.pr_number=$2 and r.status='review'`, repoID, pr)
}

type Alert struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"-"`
	Kind      string    `json:"kind"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	IssueID   string    `json:"issueId"`
	Read      bool      `json:"read"`
	CreatedAt time.Time `json:"createdAt"`
}

const alertColumns = `a.id, a.user_id, a.kind, a.title, a.body, a.issue_id, a.read, a.created_at`

func (s *Store) Alerts(ctx context.Context, userID int64) ([]Alert, error) {
	return many[Alert](ctx, s.db, `select `+alertColumns+` from alerts a where a.user_id=$1 order by a.created_at desc, a.id desc limit 100`, userID)
}

func (s *Store) AddAlert(ctx context.Context, a Alert) error {
	_, err := s.db.Exec(ctx, `insert into alerts (user_id, kind, title, body, issue_id) values ($1,$2,$3,$4,$5)`, a.UserID, a.Kind, a.Title, a.Body, a.IssueID)
	return err
}

// AlertOnce adds an alert unless the same one was already sent since the given time.
func (s *Store) AlertOnce(ctx context.Context, a Alert, since time.Time) error {
	_, err := s.db.Exec(ctx, `insert into alerts (user_id, kind, title, body, issue_id) select $1,$2,$3,$4,$5
		where not exists (select 1 from alerts where user_id=$1 and kind=$2 and title=$3 and created_at >= $6)`, a.UserID, a.Kind, a.Title, a.Body, a.IssueID, since)
	return err
}

// ReadAlerts marks one issue's alerts as read, or all of them when issueID is empty.
func (s *Store) ReadAlerts(ctx context.Context, userID int64, issueID string) error {
	_, err := s.db.Exec(ctx, `update alerts set read=true where user_id=$1 and not read and ($2='' or issue_id=$2)`, userID, issueID)
	return err
}

type Mail struct {
	ID    int64
	Email string
	Title string
	Body  string
}

// TakeMail marks the next emails as sent and returns them. A failed email is not repeated, because the alert is also in the app.
func (s *Store) TakeMail(ctx context.Context) ([]Mail, error) {
	return many[Mail](ctx, s.db, `with due as (update alerts set emailed=true where not emailed and created_at > now() - interval '1 hour' returning *)
		select a.id, u.email, a.title, a.body from due a join users u on u.id=a.user_id
		where u.email<>'' and not u.disabled and ((a.kind='ready' and u.email_ready) or (a.kind='stuck' and u.email_stuck) or (a.kind='limit' and u.email_limit))`)
}

// Spent is this month's cost for one person.
func (s *Store) Spent(ctx context.Context, userID int64) (spent, limit float64, err error) {
	err = s.db.QueryRow(ctx, `select (select coalesce(sum(cost),0) from runs where user_id=$1 and created_at >= date_trunc('month', now()))::float8,
		(select monthly_limit from users where id=$1)::float8`, userID).Scan(&spent, &limit)
	return
}

type Day struct {
	Date   string  `json:"date"`
	Opened int     `json:"opened"`
	Needed int     `json:"needed"`
	Cost   float64 `json:"cost"`
}

type RepoStat struct {
	Repo   string  `json:"repo"`
	Opened int     `json:"opened"`
	Needed int     `json:"needed"`
	Cost   float64 `json:"cost"`
}

type Dashboard struct {
	Days           []Day      `json:"days"`
	Repos          []RepoStat `json:"repos"`
	TypicalMinutes *float64   `json:"typicalMinutes"`
	Spent          float64    `json:"spent"`
	MonthlyLimit   float64    `json:"monthlyLimit"`
	Places         int        `json:"places"` // how many runs can work at once, for everyone together
	Busy           int        `json:"busy"`   // how many of those places are taken, also by other people
}

// A finished run either opened a pull request, or needed a person. Runs you stopped yourself count as neither.
const outcome = `count(*) filter (where pr_number > 0)::int as opened, count(*) filter (where pr_number = 0 and status in ('stuck','fixed','failed'))::int as needed, coalesce(sum(cost),0)::float8 as cost`

func (s *Store) Dashboard(ctx context.Context, userID int64, days int, tz string) (d Dashboard, err error) {
	d.Days, err = many[Day](ctx, s.db, `with day as (select generate_series((now() at time zone $3)::date - ($2::int - 1), (now() at time zone $3)::date, '1 day')::date as d)
		select to_char(day.d, 'YYYY-MM-DD') as date, `+outcome+` from day
		left join runs on runs.user_id=$1 and (runs.created_at at time zone $3)::date = day.d group by day.d order by day.d`, userID, days, tz)
	if err != nil {
		return
	}
	const recent = ` from runs where user_id=$1 and (created_at at time zone $3)::date > (now() at time zone $3)::date - $2::int`
	d.Repos, err = many[RepoStat](ctx, s.db, `select repo, `+outcome+recent+` group by repo order by count(*) desc, repo limit 6`, userID, days, tz)
	if err != nil {
		return
	}
	err = s.db.QueryRow(ctx, `select (percentile_cont(0.5) within group (order by extract(epoch from pr_at - started_at) / 60))::float8`+recent+` and pr_at is not null`, userID, days, tz).Scan(&d.TypicalMinutes)
	if err != nil {
		return
	}
	if err = s.db.QueryRow(ctx, `select count(*) from runs where status='running'`).Scan(&d.Busy); err != nil {
		return
	}
	d.Spent, d.MonthlyLimit, err = s.Spent(ctx, userID)
	return
}
