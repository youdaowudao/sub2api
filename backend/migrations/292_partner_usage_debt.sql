-- Only a short payment needs a per-customer split. The balance row serializes
-- debits and credits for the same customer. No rows for fully paid usage.
CREATE TABLE IF NOT EXISTS partner_usage_debt (
    site_id BIGINT NOT NULL,
    customer_id BIGINT NOT NULL REFERENCES users(id),
    hour_start TIMESTAMPTZ NOT NULL,
    main_due NUMERIC(30,8) NOT NULL CHECK (main_due >= 0),
    owner_due NUMERIC(30,8) NOT NULL CHECK (owner_due >= 0),
    PRIMARY KEY (site_id,customer_id,hour_start),
    FOREIGN KEY (site_id,hour_start) REFERENCES partner_hourly_usage(site_id,hour_start),
    CHECK (main_due + owner_due > 0)
);

-- Called only for a posted customer credit, while the user's balance is locked.
-- VOLATILE takes a fresh snapshot after a wait for a concurrent debit. Within
-- each share pay the oldest hours first, with all wholesale costs taking priority.
CREATE OR REPLACE FUNCTION partner_collect_usage_debt(
    p_site BIGINT, p_customer BIGINT, p_amount NUMERIC
) RETURNS NUMERIC LANGUAGE plpgsql VOLATILE AS $$
DECLARE
    part RECORD;
    collected NUMERIC := 0;
BEGIN
    FOR part IN
        WITH debt AS (
            SELECT hour_start, main_due, owner_due,
                   sum(main_due) OVER () AS all_main,
                   sum(main_due) OVER by_hour AS through_main,
                   sum(owner_due) OVER by_hour AS through_owner
            FROM partner_usage_debt
            WHERE site_id=p_site AND customer_id=p_customer
            WINDOW by_hour AS (ORDER BY hour_start)
        )
        SELECT hour_start, main_due, owner_due,
               least(main_due, greatest(0, p_amount - (through_main-main_due))) AS to_main,
               least(owner_due, greatest(0, p_amount - all_main - (through_owner-owner_due))) AS to_owner
        FROM debt ORDER BY hour_start
    LOOP
        CONTINUE WHEN part.to_main + part.to_owner = 0;
        IF part.to_main = part.main_due AND part.to_owner = part.owner_due THEN
            DELETE FROM partner_usage_debt
            WHERE site_id=p_site AND customer_id=p_customer AND hour_start=part.hour_start;
        ELSE
            UPDATE partner_usage_debt
            SET main_due=main_due-part.to_main, owner_due=owner_due-part.to_owner
            WHERE site_id=p_site AND customer_id=p_customer AND hour_start=part.hour_start;
        END IF;

        UPDATE partner_hourly_usage
        SET amount_paid=amount_paid+part.to_main+part.to_owner,
            main_income=main_income+part.to_main,
            owner_income=owner_income+part.to_owner
        WHERE site_id=p_site AND hour_start=part.hour_start;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'partner usage hour missing during collection';
        END IF;
        collected := collected + part.to_main + part.to_owner;
    END LOOP;
    RETURN collected;
END;
$$;
