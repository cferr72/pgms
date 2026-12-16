pgms manages PostgreSQL from the command line: run SQL, check a script
before it runs, and test the saved connections. Every call is stateless and
non-interactive: it prints one result on stdout and exits with a code that
says how it went.
<!-- full -->

It is the command-line half of pgMS, a terminal management tool for
PostgreSQL. A connection is a profile the user saved in its interactive UI,
or a libpq service; the command line only reads that configuration and
never saves a profile or a password.
