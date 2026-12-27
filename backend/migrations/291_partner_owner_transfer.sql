-- One successful opening transfer per main account, including after a pause.
CREATE UNIQUE INDEX partner_once_per_owner ON partner_wallet_entries(actor_id)
    WHERE kind='owner_transfer';
