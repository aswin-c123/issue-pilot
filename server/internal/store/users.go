package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type User struct {
	ID           int64   `json:"-"`
	Username     string  `json:"username"`
	PasswordHash string  `json:"-"`
	Role         string  `json:"role"`
	MonthlyLimit float64 `json:"monthlyLimit"`
	Disabled     bool    `json:"-"`
	Email        string  `json:"email"`
	EmailReady   bool    `json:"emailReady"`
	EmailStuck   bool    `json:"emailStuck"`
	EmailLimit   bool    `json:"emailLimit"`
}

const userColumns = `u.id, u.username, u.password_hash, u.role, u.monthly_limit::float8, u.disabled, u.email, u.email_ready, u.email_stuck, u.email_limit`

func (s *Store) UserByName(ctx context.Context, name string) (User, bool, error) {
	return one[User](ctx, s.db, `select `+userColumns+` from users u where lower(username)=lower($1) and not disabled`, name)
}

func (s *Store) UserBySession(ctx context.Context, hash []byte) (User, bool, error) {
	return one[User](ctx, s.db, `select `+userColumns+` from sessions s join users u on u.id=s.user_id
		where s.token_hash=$1 and s.expires_at > now() and not u.disabled`, hash)
}

func (s *Store) CreateSession(ctx context.Context, userID int64, hash []byte, expires time.Time) error {
	_, err := s.db.Exec(ctx, `insert into sessions (token_hash, user_id, expires_at) values ($1,$2,$3)`, hash, userID, expires)
	return err
}

func (s *Store) DeleteSession(ctx context.Context, hash []byte) error {
	_, err := s.db.Exec(ctx, `delete from sessions where token_hash=$1`, hash)
	return err
}

func (s *Store) DeleteSessions(ctx context.Context, userID int64) error {
	_, err := s.db.Exec(ctx, `delete from sessions where user_id=$1`, userID)
	return err
}

// SetPassword also signs the person out everywhere, in case someone else knew the old password.
func (s *Store) SetPassword(ctx context.Context, userID int64, hash string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `update users set password_hash=$2 where id=$1`, userID, hash); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `delete from sessions where user_id=$1`, userID)
		return err
	})
}

func (s *Store) SaveEmail(ctx context.Context, u User) error {
	_, err := s.db.Exec(ctx, `update users set email=$2, email_ready=$3, email_stuck=$4, email_limit=$5 where id=$1`,
		u.ID, u.Email, u.EmailReady, u.EmailStuck, u.EmailLimit)
	return err
}

type Invite struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Role         string    `json:"role"`
	UserID       *int64    `json:"-"`
	MonthlyLimit float64   `json:"monthlyLimit"`
	ExpiresAt    time.Time `json:"expiresAt"`
	Reset        bool      `json:"reset"`
}

const inviteColumns = `id, name, role, user_id, monthly_limit::float8, expires_at, user_id is not null as reset`

func (s *Store) CreateInvite(ctx context.Context, v Invite, hash []byte) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if v.UserID != nil { // a new reset link replaces the old ones
			if _, err := tx.Exec(ctx, `delete from invites where user_id=$1 and used_at is null`, *v.UserID); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `insert into invites (token_hash, name, role, user_id, monthly_limit, expires_at) values ($1,$2,$3,$4,$5,$6)`,
			hash, v.Name, v.Role, v.UserID, v.MonthlyLimit, v.ExpiresAt)
		return err
	})
}

func (s *Store) InviteByToken(ctx context.Context, hash []byte) (Invite, bool, error) {
	return one[Invite](ctx, s.db, `select `+inviteColumns+` from invites where token_hash=$1 and used_at is null and expires_at > now()`, hash)
}

func (s *Store) OpenInvites(ctx context.Context) ([]Invite, error) {
	return many[Invite](ctx, s.db, `select `+inviteColumns+` from invites where used_at is null and expires_at > now() order by id desc`)
}

func (s *Store) DeleteInvite(ctx context.Context, id int64) error {
	_, err := s.db.Exec(ctx, `delete from invites where id=$1 and used_at is null`, id)
	return err
}

// UseInvite creates the account, or sets the new password, and uses up the link in the same step.
func (s *Store) UseInvite(ctx context.Context, tokenHash []byte, username, passwordHash string) (id int64, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		v, found, err := one[Invite](ctx, tx, `update invites set used_at=now() where token_hash=$1 and used_at is null and expires_at > now() returning `+inviteColumns, tokenHash)
		if err != nil {
			return err
		}
		if !found {
			return Refuse(410, "This link was already used or has expired. Ask your admin for a new one.")
		}
		if v.UserID != nil {
			id = *v.UserID
			if _, err := tx.Exec(ctx, `update users set password_hash=$2 where id=$1`, id, passwordHash); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `delete from sessions where user_id=$1`, id)
			return err
		}
		return tx.QueryRow(ctx, `insert into users (username, password_hash, role, monthly_limit) values ($1,$2,$3,$4) returning id`,
			username, passwordHash, v.Role, v.MonthlyLimit).Scan(&id)
	})
	if isDuplicate(err) {
		return 0, Refuse(409, "That username is taken. Choose another one.")
	}
	return id, err
}

func (s *Store) HasUsers(ctx context.Context) (yes bool, err error) {
	err = s.db.QueryRow(ctx, `select exists(select 1 from users)`).Scan(&yes)
	return
}

type Person struct {
	Username     string  `json:"username"`
	Role         string  `json:"role"`
	Disabled     bool    `json:"disabled"`
	Spent        float64 `json:"spent"`
	MonthlyLimit float64 `json:"monthlyLimit"`
}

func (s *Store) People(ctx context.Context) ([]Person, error) {
	return many[Person](ctx, s.db, `select username, role, disabled, monthly_limit::float8,
		(select coalesce(sum(cost), 0) from runs r where r.user_id=u.id and r.created_at >= date_trunc('month', now()))::float8 as spent
		from users u order by role, lower(username)`)
}

// UpdatePerson changes a member. Turning someone off signs them out, stops their runs and pauses their repositories.
func (s *Store) UpdatePerson(ctx context.Context, username string, limit float64, disabled bool) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var id int64
		err := tx.QueryRow(ctx, `update users set monthly_limit=$2, disabled=$3 where lower(username)=lower($1) and (role<>'admin' or not $3) returning id`, username, limit, disabled).Scan(&id)
		if err == pgx.ErrNoRows {
			return Refuse(400, "That person cannot be changed.")
		}
		if err != nil || !disabled {
			return err
		}
		for _, sql := range []string{
			`delete from sessions where user_id=$1`,
			`update repos set auto=false where user_id=$1`,
			`update runs set status='stopped', message='This account was turned off.' where user_id=$1 and status='queued'`,
			`update runs set cancel=true where user_id=$1 and status='running'`,
		} {
			if _, err := tx.Exec(ctx, sql, id); err != nil {
				return err
			}
		}
		return nil
	})
}
