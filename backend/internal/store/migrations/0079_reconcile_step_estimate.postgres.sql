-- Cost-lookup providers settle at logged real cost times markup, so a step there is only an estimate; fold any discount or cost multiplier into the static rates (same factor as dispatch.ReconcileEstimate) and clear both fields.
UPDATE chain_steps
SET static_input_per_m = static_input_per_m * COALESCE(cost_multiplier, (100 - discount_percent) / 100.0),
    static_output_per_m = static_output_per_m * COALESCE(cost_multiplier, (100 - discount_percent) / 100.0),
    static_cache_read_per_m = static_cache_read_per_m * COALESCE(cost_multiplier, (100 - discount_percent) / 100.0),
    static_cache_write_per_m = static_cache_write_per_m * COALESCE(cost_multiplier, (100 - discount_percent) / 100.0),
    discount_percent = NULL,
    cost_multiplier = NULL
WHERE discount_percent IS NOT NULL
  AND provider IN (SELECT id FROM custom_providers WHERE cost_lookup <> '');
