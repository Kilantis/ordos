use qdrant_edge::*;
use serde::Deserialize;
use serde_json::{json, Value};
use std::path::Path;

pub struct Index {
    shard: EdgeShard,
    dimensions: usize,
}

#[derive(Deserialize)]
struct Config {
    path: String,
    dimensions: usize,
    threads: usize,
}

#[derive(Deserialize)]
struct Point {
    id: u64,
    vector: Vec<f32>,
    payload: Value,
}

#[derive(Deserialize)]
#[serde(tag = "operation", rename_all = "snake_case")]
enum Request {
    Upsert {
        points: Vec<Point>,
    },
    Delete {
        ids: Vec<u64>,
    },
    SetPayload {
        ids: Vec<u64>,
        payload: Value,
    },
    Search {
        vector: Vec<f32>,
        filter: ScopeFilter,
        limit: usize,
    },
    Flush,
    Optimize,
}

impl Index {
    pub fn open(value: Value) -> Result<Self, String> {
        let config: Config = serde_json::from_value(value).map_err(|e| e.to_string())?;
        if !(1..=4096).contains(&config.dimensions) || !(1..=256).contains(&config.threads) {
            return Err("invalid dimensions or thread limit".into());
        }
        // Deserialize to avoid relying on an unexported graph-memory enum.
        let hnsw: HnswIndexConfig = serde_json::from_value(json!({
            "m":16, "ef_construct":128, "full_scan_threshold":1000,
            "max_indexing_threads":config.threads, "memory":"cold"
        }))
        .map_err(|e| e.to_string())?;
        if serde_json::to_value(&hnsw).map_err(|e| e.to_string())?["memory"] != "cold" {
            return Err("disk-backed HNSW is unavailable".into());
        }
        let settings = EdgeConfig::builder()
            .vector(
                "v",
                EdgeVectorParams::builder(config.dimensions, Distance::Cosine)
                    .memory(Memory::Cold)
                    .build(),
            )
            .payload_memory(Memory::Cold)
            .hnsw_config(hnsw)
            .max_search_threads(config.threads)
            .optimizers(EdgeOptimizersConfig {
                default_segment_number: Some(1),
                ..Default::default()
            })
            .build();
        let shard =
            EdgeShard::load(Path::new(&config.path), Some(settings)).map_err(|e| e.to_string())?;
        let schema: PayloadFieldSchema =
            serde_json::from_value(json!({"type":"keyword", "memory":"cold"}))
                .map_err(|e| e.to_string())?;
        if !matches!(&schema, PayloadFieldSchema::FieldParams(params) if params.is_cold()) {
            return Err("disk-backed payload indexes are unavailable".into());
        }
        for field in ["scope", "key", "sourceName", "language"] {
            shard
                .update(UpdateOperation::FieldIndexOperation(
                    FieldIndexOperations::CreateIndex(CreateIndex {
                        field_name: JsonPath::try_from(field)
                            .map_err(|_| "invalid payload field")?,
                        field_schema: Some(schema.clone()),
                    }),
                ))
                .map_err(|e| e.to_string())?;
        }
        Ok(Self {
            shard,
            dimensions: config.dimensions,
        })
    }

    fn check_vector(&self, vector: &[f32]) -> Result<(), String> {
        if vector.len() != self.dimensions || vector.iter().any(|v| !v.is_finite()) {
            return Err("invalid vector".into());
        }
        Ok(())
    }

    pub fn call(&self, value: Value) -> Result<Value, String> {
        let request: Request = serde_json::from_value(value).map_err(|e| e.to_string())?;
        match request {
            Request::Upsert { points } => {
                if points.is_empty() || points.len() > 256 {
                    return Err("invalid point count".into());
                }
                for p in &points {
                    self.check_vector(&p.vector)?;
                }
                let points = points
                    .into_iter()
                    .map(|p| {
                        PointStruct::new(p.id, Vectors::new_named([("v", p.vector)]), p.payload)
                            .into()
                    })
                    .collect();
                self.shard
                    .update(UpdateOperation::PointOperation(
                        PointOperations::UpsertPoints(PointInsertOperations::PointsList(points)),
                    ))
                    .map_err(|e| e.to_string())?;
                Ok(Value::Null)
            }
            Request::Delete { ids } => {
                if ids.is_empty() || ids.len() > 4096 {
                    return Err("invalid delete count".into());
                }
                self.shard
                    .update(UpdateOperation::PointOperation(
                        PointOperations::DeletePoints {
                            ids: ids.into_iter().map(Into::into).collect(),
                        },
                    ))
                    .map_err(|e| e.to_string())?;
                Ok(Value::Null)
            }
            Request::SetPayload { ids, payload } => {
                if ids.is_empty() || ids.len() > 4096 {
                    return Err("invalid payload update count".into());
                }
                self.shard
                    .update(UpdateOperation::PayloadOperation(
                        PayloadOps::OverwritePayload(SetPayloadOp {
                            payload: serde_json::from_value(payload).map_err(|e| e.to_string())?,
                            points: Some(ids.into_iter().map(Into::into).collect()),
                            filter: None,
                            key: None,
                        }),
                    ))
                    .map_err(|e| e.to_string())?;
                Ok(Value::Null)
            }
            Request::Search {
                vector,
                filter,
                limit,
            } => {
                self.check_vector(&vector)?;
                let filter = filter.build()?;
                if !(1..=4096).contains(&limit) {
                    return Err("invalid search limit".into());
                }
                let request = QueryRequestBuilder::new(limit)
                    .query(ScoringQuery::Vector(QueryEnum::Nearest(NamedQuery::new(
                        vector.into(),
                        "v",
                    ))))
                    .filter(filter)
                    .params(SearchParams {
                        hnsw_ef: Some(limit.max(128)),
                        ..Default::default()
                    })
                    .build();
                let hits = self.shard.query(request).map_err(|e| e.to_string())?;
                let mut result = Vec::with_capacity(hits.len());
                for hit in hits {
                    let PointId::NumId(id) = hit.id else {
                        return Err("unexpected point ID".into());
                    };
                    result.push(json!({"id":id, "score":hit.score}));
                }
                Ok(Value::Array(result))
            }
            Request::Flush => self
                .shard
                .flush()
                .map(|_| Value::Null)
                .map_err(|e| e.to_string()),
            Request::Optimize => self
                .shard
                .optimize()
                .map(Value::Bool)
                .map_err(|e| e.to_string()),
        }
    }
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct ScopeFilter {
    alternatives: Vec<ScopeAlternative>,
    sources: Option<Vec<String>>,
    languages: Option<Vec<String>>,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct ScopeAlternative {
    scope: Option<String>,
    keys: Option<Vec<String>>,
}

impl ScopeFilter {
    fn build(self) -> Result<Filter, String> {
        if self.alternatives.is_empty() || self.alternatives.len() > 256 {
            return Err("scope alternatives required, maximum 256".into());
        }
        let mut alternatives = Vec::with_capacity(self.alternatives.len());
        for alternative in self.alternatives {
            let mut must = Vec::new();
            if let Some(scope) = alternative.scope {
                must.push(field("scope", vec![scope])?);
            }
            if let Some(keys) = alternative.keys {
                must.push(field("key", keys)?);
            }
            alternatives.push(Condition::Filter(Filter {
                must: Some(must),
                ..Default::default()
            }));
        }
        let mut must = Vec::new();
        for (key, values) in [("sourceName", self.sources), ("language", self.languages)] {
            if let Some(values) = values {
                if values.len() > 256 || values.iter().any(String::is_empty) {
                    return Err("invalid source or language filter".into());
                }
                if !values.is_empty() {
                    must.push(field(key, values)?);
                }
            }
        }
        Ok(Filter {
            should: Some(alternatives),
            must: Some(must),
            ..Default::default()
        })
    }
}

fn field(key: &str, values: Vec<String>) -> Result<Condition, String> {
    if values.is_empty() || values.len() > 8192 {
        return Err("invalid filter value count".into());
    }
    Ok(Condition::Field(FieldCondition::new_match(
        JsonPath::try_from(key).map_err(|_| "invalid filter field")?,
        Match::new_any(AnyVariants::Strings(values.into_iter().collect())),
    )))
}
