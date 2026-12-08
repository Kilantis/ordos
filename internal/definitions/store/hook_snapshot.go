package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/workflow"
)

// SnapshotForHookPath reads only the requested endpoint and its dependencies.
// Unrecognized public paths do not load workflow definitions or secrets.
func (s *Store) SnapshotForHookPath(ctx context.Context, path string) (Snapshot, error) {
	snapshot := Snapshot{Workflows: make(map[string]workflow.Spec[definitions.Job])}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id,revision,definition FROM `+s.prefix+`hook_endpoints
			WHERE json_extract(definition,'$.path')<>'' AND (json_extract(definition,'$.path')=?
			OR substr(?,1,length(json_extract(definition,'$.path'))+1)=json_extract(definition,'$.path')||'/')
			ORDER BY rowid`, path, path)
		if err != nil {
			return err
		}
		for rows.Next() {
			endpoint, err := readEndpoint(rows)
			if err != nil {
				rows.Close()
				return err
			}
			snapshot.Endpoints = append(snapshot.Endpoints, endpoint)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, endpoint := range snapshot.Endpoints {
			rows, err := tx.QueryContext(ctx, `SELECT w.id, w.spec FROM `+s.prefix+`hook_workflows hw
				JOIN `+s.prefix+`workflows w ON w.id = hw.workflow_id
				WHERE hw.endpoint_id = ?`, endpoint.ID)
			if err != nil {
				return err
			}
			for rows.Next() {
				var id, data string
				if err := rows.Scan(&id, &data); err != nil {
					rows.Close()
					return err
				}
				var spec workflow.Spec[definitions.Job]
				if err := json.Unmarshal([]byte(data), &spec); err != nil {
					rows.Close()
					return err
				}
				snapshot.Workflows[id] = spec
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
		}
		return nil
	})
	return snapshot, err
}
