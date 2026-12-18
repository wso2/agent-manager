-- Code generated from tests/modules/testmod/schema/002_pins.yaml by `make schema`. DO NOT EDIT.

CREATE TABLE mod_testmod_project_pins (
    project_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    org_id NCHAR(36) COLLATE Latin1_General_100_BIN2 NOT NULL,
    CONSTRAINT pk_mod_testmod_project_pins PRIMARY KEY (project_id)
);
