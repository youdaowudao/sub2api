-- The company keeps its original identity. A range without an upper bound
-- means its owner is currently using the account as an individual.
ALTER TABLE enterprises
    ADD COLUMN personal_periods tstzmultirange NOT NULL DEFAULT '{}',
    ADD COLUMN personal_notify_enabled boolean,
    ADD COLUMN company_notify_enabled boolean NOT NULL DEFAULT true;
