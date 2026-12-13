-- Member reservation pages seek by (workspace, reservation), across all call kinds.
CREATE INDEX ai_gateway_reservations_workspace_id_idx ON plume.ai_gateway_reservations(workspace_id,id);
