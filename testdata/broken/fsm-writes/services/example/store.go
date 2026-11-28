package example

const directDeadlineWrite = `UPDATE
	fsm.machines SET deadline_at=$1 WHERE kind=$2 AND id=$3`
