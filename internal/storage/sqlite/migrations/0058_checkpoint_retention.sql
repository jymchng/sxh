-- PERF-DMN-16: checkpoints are bounded. Only the newest checkpoint of a
-- turn and its turn_limit checkpoint are read (the turn's outcome);
-- older ones are removed as new ones are written (CheckpointRepo.SaveTx)
-- and here, once, for the turns stored so far.
DELETE FROM checkpoints WHERE stage <> 'turn_limit' AND rowid NOT IN (
    SELECT MAX(rowid) FROM checkpoints GROUP BY turn_id);
