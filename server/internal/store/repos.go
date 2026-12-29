package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type Repo struct {
	ID             int64      `json:"-"`
	UserID         int64      `json:"-"`
	Name           string     `json:"name"`
	InstallationID int64      `json:"-"`
	Private        bool       `json:"private"`
	Archived       bool       `json:"archived"`
	Auto           bool       `json:"auto"`
	AutoSince      *time.Time `json:"-"`
	Who            string     `json:"who"`
	MaxPerDay      int        `json:"maxPerDay"`
	CheckCommand   string     `json:"checkCommand"`
}

const repoColumns = `id, user_id, name, installation_id, private, archived, auto, auto_since, who, max_per_day, check_command`

func (s *Store) Repos(ctx context.Context, userID int64) ([]Repo, error) {
	return many[Repo](ctx, s.db, `select `+repoColumns+` from repos where user_id=$1 and active order by lower(name)`, userID)
}

func (s *Store) Repo(ctx context.Context, userID int64, name string) (Repo, error) {
	r, found, err := one[Repo](ctx, s.db, `select `+repoColumns+` from repos where user_id=$1 and lower(name)=lower($2) and active`, userID, name)
	if err == nil && !found {
		err = Refuse(404, "That repository is not connected to your account.")
	}
	return r, err
}

// RepoByName is for GitHub events, which do not belong to a signed-in person.
func (s *Store) RepoByName(ctx context.Context, name string) (Repo, bool, error) {
	return one[Repo](ctx, s.db, `select `+repoColumns+` from repos where lower(name)=lower($1) and active`, name)
}

func (s *Store) AutoRepos(ctx context.Context) ([]Repo, error) {
	return many[Repo](ctx, s.db, `select `+repoColumns+` from repos where active and auto and not archived`)
}

// ConnectRepos saves what GitHub says this person can use. It returns the names that belong to someone else here.
func (s *Store) ConnectRepos(ctx context.Context, userID int64, repos []Repo) (taken []string, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		for _, r := range repos {
			tag, err := tx.Exec(ctx, `insert into repos (user_id, name, installation_id, private, archived) values ($1,$2,$3,$4,$5)
				on conflict (lower(name)) do update set user_id=$1, name=$2, installation_id=$3, private=$4, archived=$5, active=true,
					auto = repos.auto and repos.active and repos.user_id=$1
				where repos.user_id=$1 or not repos.active`, userID, r.Name, r.InstallationID, r.Private, r.Archived)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				taken = append(taken, r.Name)
			}
		}
		return nil
	})
	return taken, err
}

// SaveRepo stores the choices a person made. Turning automatic runs on starts with new issues only.
func (s *Store) SaveRepo(ctx context.Context, r Repo) error {
	_, err := s.db.Exec(ctx, `update repos set auto_since = case when $3 and not auto then now() else auto_since end,
		auto=$3, who=$4, max_per_day=$5, check_command=$6 where id=$1 and user_id=$2`, r.ID, r.UserID, r.Auto, r.Who, r.MaxPerDay, r.CheckCommand)
	return err
}

// DisconnectRepos is called when access is removed on GitHub. No names means the whole installation is gone.
func (s *Store) DisconnectRepos(ctx context.Context, installationID int64, names []string) error {
	_, err := s.db.Exec(ctx, `with gone as (update repos set active=false, auto=false
			where installation_id=$1 and (cardinality($2::text[])=0 or name = any($2)) returning id)
		update runs set status=case when status='queued' then 'stopped' else status end, cancel=true
			where repo_id in (select id from gone) and status in ('queued','running')`, installationID, append([]string{}, names...))
	return err
}
