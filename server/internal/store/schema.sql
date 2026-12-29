-- Runs once, on an empty database. Later changes go in new numbered files.
create table users (
  id bigint generated always as identity primary key,
  username text not null,
  password_hash text not null,
  role text not null check (role in ('admin', 'member')),
  monthly_limit numeric(10,2) not null default 15,
  disabled boolean not null default false,
  email text not null default '',
  email_ready boolean not null default true,
  email_stuck boolean not null default true,
  email_limit boolean not null default true,
  created_at timestamptz not null default now()
);
create unique index users_name on users (lower(username));

-- Invite links and password reset links. Only a hash is kept, so a stolen database holds no working links.
create table invites (
  id bigint generated always as identity primary key,
  token_hash bytea not null unique,
  name text not null,
  role text not null default 'member' check (role in ('admin', 'member')),
  user_id bigint references users on delete cascade, -- set for a password reset
  monthly_limit numeric(10,2) not null default 15,
  expires_at timestamptz not null,
  used_at timestamptz
);

create table sessions (
  token_hash bytea primary key,
  user_id bigint not null references users on delete cascade,
  expires_at timestamptz not null
);
create index sessions_user on sessions (user_id);

create table repos (
  id bigint generated always as identity primary key,
  user_id bigint not null references users on delete cascade,
  name text not null, -- "owner/repo"
  installation_id bigint not null default 0,
  private boolean not null default false,
  archived boolean not null default false,
  active boolean not null default true, -- false after access is removed on GitHub
  auto boolean not null default false,
  auto_since timestamptz, -- issues older than this never start by themselves
  who text not null default 'team' check (who in ('team', 'label')),
  max_per_day integer not null default 5,
  check_command text not null default ''
);
create unique index repos_name on repos (lower(name)); -- one owner per repository
create index repos_user on repos (user_id);

create table runs (
  id uuid primary key default gen_random_uuid(),
  user_id bigint not null references users on delete cascade,
  repo_id bigint not null references repos on delete cascade,
  repo text not null,
  number integer not null,
  title text not null,
  status text not null default 'queued'
    check (status in ('queued','running','stuck','fixed','review','merged','stopped','failed','discarded')),
  auto boolean not null default false,
  detail text not null default '',
  step integer not null default 0,
  log text[] not null default '{}',
  message text not null default '',
  plan text not null default '',
  diff text not null default '',
  cost numeric(10,4) not null default 0,
  checks text not null default '',
  check_output text not null default '',
  pr_number integer not null default 0,
  pr_url text not null default '',
  pr_sha text not null default '',
  session_id text not null default '', -- lets a new worker reconnect to the same agent
  worker text not null default '',     -- which worker holds this run
  beat_at timestamptz,                 -- that worker's last sign of life
  cancel boolean not null default false,
  merging_at timestamptz,
  queued_at timestamptz not null default now(),
  created_at timestamptz not null default now(),
  started_at timestamptz,
  pr_at timestamptz
);
-- The database itself refuses a second active run for the same issue.
create unique index runs_one_active on runs (repo_id, number) where status in ('queued','running','review');
create index runs_user on runs (user_id, created_at desc);
create index runs_waiting on runs (queued_at) where status in ('queued','running');

create table alerts (
  id bigint generated always as identity primary key,
  user_id bigint not null references users on delete cascade,
  kind text not null check (kind in ('ready','stuck','done','limit')),
  title text not null,
  body text not null default '',
  issue_id text not null default '',
  read boolean not null default false,
  emailed boolean not null default false,
  created_at timestamptz not null default now()
);
create index alerts_user on alerts (user_id, created_at desc);

-- GitHub sometimes sends the same event twice.
create table deliveries (id text primary key, at timestamptz not null default now());

create table settings (
  one boolean primary key default true check (one),
  auto boolean not null default true,
  run_limit numeric(10,2) not null default 2,
  month_limit numeric(10,2) not null default 60
);
insert into settings default values;
