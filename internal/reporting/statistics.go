package reporting

import (
	"context"
	"database/sql"
	"fmt"

	"code.kilantis.com/ordos/internal/workflow"
)

type StateStatistic struct {
	Key                        string   `json:"key" doc:"Grouping value; for element, a JSON-encoded [type,id] pair."`
	State                      string   `json:"state"`
	Count                      int64    `json:"count"`
	Retries                    int64    `json:"retries" doc:"Attempts numbered above one; zero for run statistics."`
	AverageDurationSeconds     *float64 `json:"averageDurationSeconds,omitempty"`
	GroupMedianDurationSeconds *float64 `json:"groupMedianDurationSeconds,omitempty" doc:"Median across completed samples in this group, irrespective of state. Repeated on each state row."`
	GroupP95DurationSeconds    *float64 `json:"groupP95DurationSeconds,omitempty" doc:"95th percentile (nearest rank) across completed samples in this group, irrespective of state. Repeated on each state row."`
	MedianDurationSeconds      *float64 `json:"medianDurationSeconds,omitempty"`
	P95DurationSeconds         *float64 `json:"p95DurationSeconds,omitempty" doc:"95th percentile (nearest rank) of this state's completed samples."`
}
type StatisticsPage struct {
	ElementCount *int64           `json:"elementCount,omitempty" doc:"Distinct elements in the whole selection, included on the first page when groupBy is omitted."`
	Items        []StateStatistic `json:"items"`
	Next         string           `json:"next,omitempty"`
}

// Statistics leaves trials out, unless the query names their element type or
// their runs.
func (s *Store) Statistics(ctx context.Context, q Query, attempts bool) (StatisticsPage, error) {
	if err := q.CheckStatistics(attempts); err != nil {
		return StatisticsPage{}, err
	}
	table, at := s.runs, "j.created_at"
	if q.Time == "ended" {
		at = "j.ended_at"
	}
	runIDColumn := "j.id"
	retry := "0"
	duration := "CASE WHEN j.state IN ('succeeded','failed','cancelled') THEN json_extract(t.value,'$.RunElapsed')/1000000000.0 END"
	join := " LEFT JOIN " + s.runTiming + " t ON t.run=j.id"
	if attempts {
		table = s.jobs
		runIDColumn = "j.run"
		// An attempt belongs to the window it started in. start_not_before is
		// the earliest a retry may start and is the zero time for an attempt
		// that was never delayed, so filtering on it drops every attempt that
		// ran without waiting.
		at = "j.started_at"
		retry = "CASE WHEN j.attempt>1 THEN 1 ELSE 0 END"
		join = ""
		duration = "CASE WHEN j.ended_at IS NOT NULL AND j.started_at IS NOT NULL THEN max(0,(julianday(j.ended_at)-julianday(j.started_at))*86400.0) END"
	}
	where, args := filter(q, at, runIDColumn)
	if q.ElementType != workflow.TrialElementType && len(q.Runs) == 0 {
		where += " AND j.element_type<>'" + workflow.TrialElementType + "'"
	}
	arm, inExperiment := s.arm(q, runIDColumn)
	if q.Experiment != "" {
		where += inExperiment
	}
	if q.Time == "ended" {
		// Only completed runs have an end time.
		where += " AND j.ended_at IS NOT NULL"
	}
	selection := " FROM " + table + " j WHERE " + where
	type row struct {
		stat   StateStatistic
		cursor string
	}
	var rows []row
	page := StatisticsPage{Items: []StateStatistic{}}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		group := "''"
		switch q.GroupBy {
		case "workflow":
			group = "j.workflow"
		case "element":
			group = "json_array(j.element_type,j.element_id)"
		case "day", "hour":
			key, err := timeKey(ctx, tx, q, at, selection, args)
			if err != nil {
				return err
			}
			// Attempts that have not started have no start time.
			group = "coalesce(" + key + ",'unknown')"
		case "step":
			group = "j.step"
		case "job":
			group = "j.job"
		case "arm":
			group = arm
		}
		// Medians average the one or two middle samples; 95th percentiles take
		// the sample at nearest rank ceil(0.95*samples).
		query := `WITH source AS (SELECT ` + group + ` AS group_key,j.state,` + retry + ` AS retried,` + duration + ` AS duration FROM ` + table + ` j` + join + ` WHERE ` + where + `),
 durations AS (SELECT group_key,state,duration,row_number() OVER(PARTITION BY group_key,state ORDER BY duration) AS row_number,count(*) OVER(PARTITION BY group_key,state) AS samples FROM source WHERE duration IS NOT NULL),
 medians AS (SELECT group_key,state,avg(duration) AS median FROM durations WHERE row_number IN ((samples+1)/2,(samples+2)/2) GROUP BY group_key,state),
 p95s AS (SELECT group_key,state,duration AS p95 FROM durations WHERE row_number=(95*samples+99)/100),
 group_durations AS (SELECT group_key,duration,row_number() OVER(PARTITION BY group_key ORDER BY duration) AS n,count(*) OVER(PARTITION BY group_key) AS samples FROM source WHERE duration IS NOT NULL),
 group_medians AS (SELECT group_key,avg(duration) AS median FROM group_durations WHERE n IN ((samples+1)/2,(samples+2)/2) GROUP BY group_key),
 group_p95s AS (SELECT group_key,duration AS p95 FROM group_durations WHERE n=(95*samples+99)/100)
 SELECT source.group_key,source.state,count(*),sum(source.retried),avg(source.duration),medians.median,group_medians.median,p95s.p95,group_p95s.p95,json_array(source.group_key,source.state)
 FROM source LEFT JOIN medians ON medians.group_key=source.group_key AND medians.state=source.state LEFT JOIN group_medians ON group_medians.group_key=source.group_key
 LEFT JOIN p95s ON p95s.group_key=source.group_key AND p95s.state=source.state LEFT JOIN group_p95s ON group_p95s.group_key=source.group_key
 GROUP BY source.group_key,source.state HAVING json_array(source.group_key,source.state)>?
 ORDER BY json_array(source.group_key,source.state) LIMIT ?`
		var err error
		rows, err = queryRows(ctx, tx, query, append(append([]any{}, args...), q.After, q.Limit+1), func(rows *sql.Rows) (row, error) {
			var r row
			err := rows.Scan(&r.stat.Key, &r.stat.State, &r.stat.Count, &r.stat.Retries, &r.stat.AverageDurationSeconds, &r.stat.MedianDurationSeconds, &r.stat.GroupMedianDurationSeconds, &r.stat.P95DurationSeconds, &r.stat.GroupP95DurationSeconds, &r.cursor)
			return r, err
		})
		if err != nil {
			return err
		}
		if q.GroupBy == "" && q.After == "" {
			var count int64
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT DISTINCT j.element_type,j.element_id"+selection+")", args...).Scan(&count); err != nil {
				return fmt.Errorf("count selected elements: %w", err)
			}
			page.ElementCount = &count
		}
		return nil
	})
	if err != nil {
		return StatisticsPage{Items: []StateStatistic{}}, err
	}
	if len(rows) > q.Limit {
		rows = rows[:q.Limit]
		page.Next = rows[len(rows)-1].cursor
	}
	for _, r := range rows {
		page.Items = append(page.Items, r.stat)
	}
	return page, nil
}
