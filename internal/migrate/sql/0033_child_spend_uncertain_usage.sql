-- Persist PROV usage-uncertainty counts per child Run so TokenBudget and CostLimitUSD
-- hard-budget fencing survives ChildResume without conflating price-only uncertainty.
ALTER TABLE child_run_spend ADD COLUMN uncertain_usage INTEGER NOT NULL DEFAULT 0 CHECK(uncertain_usage>=0);
