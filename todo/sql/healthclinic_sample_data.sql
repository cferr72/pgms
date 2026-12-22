-- Optional synthetic data. Run after healthclinic_database.sql and, if
-- wanted, healthclinic_pictures.sql. Each run appends one independent batch.
BEGIN;

DO $$
DECLARE
    new_doctors integer := 10;
    new_patients integer := 100;
    new_appointments integer := 200;
    batch text := txid_current()::text;
    specialty_ids integer[];
    medication_ids integer[];
    picture_ids integer[];
    doctor_ids integer[];
    patient_ids integer[];
    appointment_ids integer[];
    record_ids integer[];
BEGIN
    LOCK TABLE dbo.specializations, dbo.medications IN SHARE ROW EXCLUSIVE MODE;

    INSERT INTO dbo.specializations (specialization_name)
    SELECT name FROM unnest(ARRAY['Cardiology', 'Dermatology', 'Endocrinology',
        'Gastroenterology', 'General Practice', 'Geriatrics', 'Haematology', 'Infectious Diseases',
        'Internal Medicine', 'Nephrology', 'Neurology', 'Obstetrics and Gynaecology',
        'Oncology', 'Ophthalmology', 'Orthopaedics', 'Otolaryngology', 'Paediatrics',
        'Physical Medicine and Rehabilitation', 'Psychiatry', 'Pulmonology', 'Radiology',
        'Rheumatology', 'Urology', 'Emergency Medicine', 'Anaesthesiology']) AS s(name)
    WHERE NOT EXISTS (SELECT FROM dbo.specializations WHERE specialization_name = s.name);

    INSERT INTO dbo.medications (medication_name, generic_name, dosage_form, strength)
    SELECT m.* FROM (VALUES
        ('Lipitor', 'Atorvastatin', 'Tablet', '20 mg'),
        ('Zocor', 'Simvastatin', 'Tablet', '40 mg'),
        ('Glucophage', 'Metformin', 'Tablet', '500 mg'),
        ('Januvia', 'Sitagliptin', 'Tablet', '100 mg'),
        ('Lantus', 'Insulin Glargine', 'Injection', '100 units/mL'),
        ('Norvasc', 'Amlodipine', 'Tablet', '5 mg'),
        ('Zestril', 'Lisinopril', 'Tablet', '10 mg'),
        ('Cozaar', 'Losartan', 'Tablet', '50 mg'),
        ('Tenormin', 'Atenolol', 'Tablet', '50 mg'),
        ('Lasix', 'Furosemide', 'Tablet', '40 mg'),
        ('Prinivil', 'Hydrochlorothiazide', 'Tablet', '25 mg'),
        ('Coumadin', 'Warfarin', 'Tablet', '5 mg'),
        ('Plavix', 'Clopidogrel', 'Tablet', '75 mg'),
        ('Eliquis', 'Apixaban', 'Tablet', '5 mg'),
        ('Amoxil', 'Amoxicillin', 'Capsule', '500 mg'),
        ('Augmentin', 'Amoxicillin/Clavulanate', 'Tablet', '875 mg'),
        ('Zithromax', 'Azithromycin', 'Tablet', '250 mg'),
        ('Cipro', 'Ciprofloxacin', 'Tablet', '500 mg'),
        ('Keflex', 'Cephalexin', 'Capsule', '500 mg'),
        ('Flagyl', 'Metronidazole', 'Tablet', '400 mg'),
        ('Tylenol', 'Paracetamol', 'Tablet', '500 mg'),
        ('Advil', 'Ibuprofen', 'Tablet', '400 mg'),
        ('Naprosyn', 'Naproxen', 'Tablet', '500 mg'),
        ('Celebrex', 'Celecoxib', 'Capsule', '200 mg'),
        ('Ultram', 'Tramadol', 'Tablet', '50 mg'),
        ('Prilosec', 'Omeprazole', 'Capsule', '20 mg'),
        ('Nexium', 'Esomeprazole', 'Capsule', '40 mg'),
        ('Zantac', 'Ranitidine', 'Tablet', '150 mg'),
        ('Zofran', 'Ondansetron', 'Tablet', '4 mg'),
        ('Ventolin', 'Salbutamol', 'Inhaler', '100 mcg/dose'),
        ('Symbicort', 'Budesonide/Formoterol', 'Inhaler', '160/4.5 mcg'),
        ('Singulair', 'Montelukast', 'Tablet', '10 mg'),
        ('Zyrtec', 'Cetirizine', 'Tablet', '10 mg'),
        ('Deltasone', 'Prednisone', 'Tablet', '20 mg'),
        ('Synthroid', 'Levothyroxine', 'Tablet', '75 mcg'),
        ('Zoloft', 'Sertraline', 'Tablet', '50 mg'),
        ('Lexapro', 'Escitalopram', 'Tablet', '10 mg'),
        ('Xanax', 'Alprazolam', 'Tablet', '0.5 mg'),
        ('Neurontin', 'Gabapentin', 'Capsule', '300 mg'),
        ('Ambien', 'Zolpidem', 'Tablet', '10 mg'),
        ('Fosamax', 'Alendronate', 'Tablet', '70 mg'),
        ('Valtrex', 'Valaciclovir', 'Tablet', '500 mg'),
        ('Diflucan', 'Fluconazole', 'Capsule', '150 mg'),
        ('Voltaren', 'Diclofenac', 'Gel', '1%'),
        ('Betnovate', 'Betamethasone', 'Cream', '0.1%')
    ) AS m(name, generic_name, dosage_form, strength)
    WHERE NOT EXISTS (SELECT FROM dbo.medications WHERE medication_name = m.name);

    SELECT array_agg(specialization_id ORDER BY specialization_id) INTO specialty_ids FROM dbo.specializations;
    SELECT array_agg(medication_id ORDER BY medication_id) INTO medication_ids FROM dbo.medications;
    SELECT array_agg(picture_id ORDER BY picture_id) INTO picture_ids FROM dbo.pictures;

    WITH inserted AS (
        INSERT INTO dbo.doctors (specialization_id, first_name, last_name, email, phone,
            license_number, is_available, portrait_picture_id)
        SELECT specialty_ids[1 + ((n - 1) / 2) % cardinality(specialty_ids)],
            (ARRAY['Alex', 'Morgan', 'Casey', 'Jamie', 'Taylor'])[1 + n % 5],
            (ARRAY['Brooks', 'Hall', 'Reed', 'Shaw', 'Stone'])[1 + (n / 2) % 5],
            format('doctor-%s-%s@example.invalid', batch, n),
            '+1202555' || lpad((100 + n % 100)::text, 4, '0'),
            format('DEMO-%s-%s', batch, n), n % 9 <> 0,
            picture_ids[1 + (n - 1) % cardinality(picture_ids)]
        FROM generate_series(1, new_doctors) n
        RETURNING doctor_id
    ) SELECT array_agg(doctor_id ORDER BY doctor_id) INTO doctor_ids FROM inserted;

    UPDATE dbo.doctors d SET supervisor_doctor_id = s.doctor_id
    FROM (
        SELECT doctor_id, lag(doctor_id) OVER (PARTITION BY specialization_id ORDER BY doctor_id) AS doctor_id_parent
        FROM dbo.doctors WHERE doctor_id = ANY(doctor_ids)
    ) child
    JOIN dbo.doctors s ON s.doctor_id = child.doctor_id_parent AND s.is_available
    WHERE d.doctor_id = child.doctor_id;

    WITH inserted AS (
        INSERT INTO dbo.patients (first_name, last_name, date_of_birth, gender, email, phone, address, registered_at)
        SELECT (ARRAY['Robin', 'Sam', 'Drew', 'Jordan', 'Avery'])[1 + n % 5],
            (ARRAY['Wood', 'Baker', 'Scott', 'Parker', 'Miller'])[1 + (n / 3) % 5],
            current_date - (3650 + (n * 131) % 28000),
            (ARRAY['F', 'M', 'X'])[1 + n % 3],
            format('patient-%s-%s@example.invalid', batch, n),
            '+1202555' || lpad((100 + n % 100)::text, 4, '0'),
            format('%s Example Lane', n),
            LOCALTIMESTAMP - make_interval(days => 550 + n % 300)
        FROM generate_series(1, new_patients) n
        RETURNING patient_id
    ) SELECT array_agg(patient_id ORDER BY patient_id) INTO patient_ids FROM inserted;

    WITH inserted AS (
        INSERT INTO dbo.appointments (patient_id, doctor_id, scheduled_at, duration_minutes, status, reason)
        SELECT patient_ids[1 + (n * 37) % cardinality(patient_ids)],
            doctor_ids[1 + (n * 7) % cardinality(doctor_ids)],
            current_date + CASE WHEN n % 10 < 2 THEN 1 + n % 60 ELSE -(1 + (n * 13) % 540) END
                + make_interval(hours => 8 + (n / 2) % 9, mins => 15 * (n % 4)),
            15 + 15 * (n % 4),
            (CASE WHEN n % 10 < 2 THEN 'Scheduled' WHEN n % 10 = 2 THEN 'Cancelled'
                WHEN n % 10 = 3 THEN 'No-Show' ELSE 'Completed' END)::reporting.appointment_status,
            (ARRAY['Routine checkup', 'Follow-up', 'Consultation', 'Screening'])[1 + n % 4]
        FROM generate_series(1, new_appointments) n
        RETURNING appointment_id
    ) SELECT array_agg(appointment_id ORDER BY appointment_id) INTO appointment_ids FROM inserted;

    WITH inserted AS (
        INSERT INTO dbo.medical_records (appointment_id, diagnosis, treatment, notes, created_at)
        SELECT appointment_id, (ARRAY['Routine follow-up', 'Seasonal allergy', 'Muscle strain'])[1 + appointment_id % 3],
            'Synthetic treatment note', 'Generated HealthClinic sample', scheduled_at + interval '30 minutes'
        FROM dbo.appointments WHERE appointment_id = ANY(appointment_ids) AND status = 'Completed'
        RETURNING record_id
    ) SELECT array_agg(record_id ORDER BY record_id) INTO record_ids FROM inserted;

    INSERT INTO dbo.prescriptions (record_id, medication_id, dosage, frequency_per_day, duration_days, instructions)
    SELECT r, medication_ids[1 + (r + n) % cardinality(medication_ids)], 'Demo dose', n, 7 + n, 'Synthetic instructions'
    FROM unnest(record_ids) r CROSS JOIN LATERAL generate_series(1, 1 + r % 3) n;

    INSERT INTO dbo.invoices (appointment_id, invoice_date, amount, is_paid, paid_at)
    SELECT appointment_id, scheduled_at, 45 + (appointment_id % 20) * 12.50, appointment_id % 4 <> 0,
        CASE WHEN appointment_id % 4 <> 0 THEN least(LOCALTIMESTAMP, scheduled_at + interval '2 days') END
    FROM dbo.appointments WHERE appointment_id = ANY(appointment_ids) AND status IN ('Completed', 'No-Show');
END;
$$;

CALL reporting.usp_refresh_patient_summary();
ANALYZE dbo.appointments;
ANALYZE reporting.audit_log;
ANALYZE reporting.patient_summary;
ANALYZE reporting.unpaid_invoices;

COMMIT;
