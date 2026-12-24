// Package cifp decodes an X-Plane CIFP file, one airport's published
// instrument procedures in ARINC 424 rows, into contract.Procedure values.
//
// It reads one file's text and knows nothing about the dataset it is built
// into: navdata decides which file is read and where the result goes, and
// navdata.ParseProcedures is the entry point everything outside navdata uses.
package cifp
