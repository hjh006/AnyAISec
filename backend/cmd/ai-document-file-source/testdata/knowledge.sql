-- In an empty integration database only. An enterprise adapter exposes the
-- same columns as views backed by the authoritative identity and ACL store.
CREATE SCHEMA scarlet_kb;
REVOKE ALL ON SCHEMA scarlet_kb FROM PUBLIC;
CREATE TABLE scarlet_kb.snapshots (
 workspace text PRIMARY KEY, revision text NOT NULL, synced_at timestamptz NOT NULL,
 valid_until timestamptz NOT NULL, complete boolean NOT NULL);
CREATE TABLE scarlet_kb.identities (
 workspace text NOT NULL,application_id text NOT NULL,principal_id text NOT NULL,
 subject_id text NOT NULL,revision text NOT NULL,enabled boolean NOT NULL,valid_until timestamptz NOT NULL,
 PRIMARY KEY(workspace,application_id,principal_id));
CREATE TABLE scarlet_kb.memberships (
 workspace text NOT NULL,group_id text NOT NULL,subject_id text NOT NULL,valid_until timestamptz NOT NULL,
 PRIMARY KEY(workspace,group_id,subject_id));
CREATE TABLE scarlet_kb.documents (
 workspace text NOT NULL,document_id text NOT NULL,version text NOT NULL,acl_version text NOT NULL,
 enabled boolean NOT NULL,valid_until timestamptz NOT NULL,body text NOT NULL,content_digest text NOT NULL,
 PRIMARY KEY(workspace,document_id));
CREATE TABLE scarlet_kb.permissions (
 workspace text NOT NULL,application_id text NOT NULL,document_id text NOT NULL,
 subject_id text,group_id text,effect text NOT NULL CHECK(effect IN ('allow','deny')),valid_until timestamptz NOT NULL,
 CHECK(num_nonnulls(subject_id,group_id)=1));
CREATE INDEX permissions_scope ON scarlet_kb.permissions(workspace,application_id,document_id);

INSERT INTO scarlet_kb.snapshots VALUES ('pilot','sync1',now(),now()+interval '4 minutes',true);
INSERT INTO scarlet_kb.identities VALUES ('pilot','app','alice','employee-11','id1',true,now()+interval '1 hour'),
 ('pilot','app','bob','employee-12','id2',true,now()+interval '1 hour');
INSERT INTO scarlet_kb.memberships VALUES ('pilot','support','employee-11',now()+interval '1 hour'),
 ('another','support','employee-12',now()+interval '1 hour'),
 ('pilot','marketing','employee-12',now()+interval '1 hour');
INSERT INTO scarlet_kb.documents SELECT 'pilot','doc','v1','acl1',true,now()+interval '1 hour',
 'Synthetic support reference',encode(sha256('Synthetic support reference'::bytea),'hex');
INSERT INTO scarlet_kb.permissions VALUES ('pilot','app','doc',NULL,'support','allow',now()+interval '1 hour');
