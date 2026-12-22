-- Optional cluster roles and database grants. Run in the new HealthClinic
-- database as the fixture owner with CREATEROLE. The NOLOGIN roles are
-- cluster-wide and must not already exist. No credentials are created.
-- SQL Server DENY, app-role passwords, keys/certificates and Service Broker
-- do not have direct PostgreSQL Object Explorer equivalents.
-- After removing the fixture database, drop the five healthclinic_* roles
-- created below if they are no longer needed.
BEGIN;

CREATE ROLE healthclinic_reader NOLOGIN;
CREATE ROLE healthclinic_writer NOLOGIN;
CREATE ROLE healthclinic_reader_user NOLOGIN;
CREATE ROLE healthclinic_owner NOLOGIN;
CREATE ROLE healthclinic_app NOLOGIN;
GRANT healthclinic_reader TO healthclinic_writer, healthclinic_reader_user;
GRANT healthclinic_writer TO healthclinic_owner;

GRANT USAGE ON SCHEMA dbo, reporting TO healthclinic_reader, healthclinic_app;
GRANT SELECT ON dbo.vw_unpaid_invoices, dbo.vw_upcoming_appointments, dbo.appointments,
    dbo.doctors, dbo.specializations, reporting.current_invoices, reporting.patient_summary,
    reporting.audit_log, reporting.unpaid_invoices TO healthclinic_reader;
-- No table-level patient SELECT: inherited privileges cannot be denied.
GRANT SELECT (patient_id, first_name, last_name) ON dbo.patients TO healthclinic_reader;
GRANT SELECT ON dbo.patients, dbo.vw_patient_history TO healthclinic_owner WITH GRANT OPTION;
GRANT SELECT ON dbo.vw_unpaid_invoices, reporting.patient_summary TO healthclinic_app;
GRANT SELECT ON dbo.vw_unpaid_invoices TO healthclinic_writer WITH GRANT OPTION;

GRANT INSERT, UPDATE, DELETE ON dbo.appointments TO healthclinic_writer;
GRANT SELECT, INSERT ON dbo.medical_records TO healthclinic_writer;
GRANT USAGE ON SEQUENCE dbo.appointments_appointment_id_seq, dbo.medical_records_record_id_seq
    TO healthclinic_writer;
CREATE POLICY writer_appointments ON dbo.appointments TO healthclinic_writer USING (true) WITH CHECK (true);
CREATE POLICY writer_medical_records ON dbo.medical_records TO healthclinic_writer
    USING (record_id > 0) WITH CHECK (record_id > 0);
-- As in the original example, the medical-record policy starts disabled:
-- PostgreSQL toggles RLS for the table, not for individual policies.

REVOKE EXECUTE ON ALL ROUTINES IN SCHEMA dbo, reporting FROM PUBLIC;
GRANT EXECUTE ON PROCEDURE dbo.usp_get_doctor_schedule(integer, date, date, refcursor)
    TO healthclinic_reader;
GRANT EXECUTE ON FUNCTION reporting.ufn_doctor_depth(integer, integer)
    TO healthclinic_reader;
GRANT EXECUTE ON PROCEDURE dbo.usp_book_appointment(integer, integer, timestamp, integer, varchar, integer),
    dbo.usp_add_medical_record(integer, varchar, text, text, integer),
    reporting.usp_complete_appointment(integer, varchar, text, text, integer),
    reporting.usp_refresh_patient_summary(bigint, timestamp)
    TO healthclinic_writer;

COMMIT;
