-- Power on: MAC address typed in by an owner; '' = use the ones the agent reports.
ALTER TABLE servers ADD COLUMN mac TEXT NOT NULL DEFAULT '';
