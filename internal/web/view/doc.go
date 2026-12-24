// Package view writes what the console's HTTP surface answers: JSON for
// scripts, event streams for the board, the Prometheus text format for a
// scraper, and the board's own page and assets. A view decides how an answer
// looks and nothing about what it is; internal/web/controller hands it the
// model's answer.
package view
