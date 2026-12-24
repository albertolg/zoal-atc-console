// plugin_probe reads one console frame on stdin and reports what the shipped
// aircraft plugin makes of it.
//
// It is this repository's only piece of C++, and it exists so the wire contract
// is pinned against the plugin's own parser rather than against this
// repository's reading of that parser. Everything it calls comes from the
// zoal-atc source tree: json_util.cpp for the hand-written JSON, and the
// telemetry and GUI frame parsers the plugin itself uses on the frames the
// console sends.
//
// One frame has no linkable parser. parse_atc_reply lives in an anonymous
// namespace inside xplane_plugin.cpp, next to the plugin's globals, so the
// atc_reply case below calls the same json_util helpers in the same order that
// function does. Keep the two in step.
//
// Output is one line per field, "name<TAB>value", with the value hex-encoded so
// a clearance containing a tab, a newline or a quote survives the trip. A field
// the parser did not produce is reported as "name<TAB>-", which is how absent
// is told from empty.

#include "zoal_atc/gui/gui_frames.hpp"
#include "zoal_atc/telemetry/telemetry_frame.hpp"
#include "zoal_atc/transport/json_util.hpp"

#include <cstdio>
#include <iostream>
#include <optional>
#include <sstream>
#include <string>

namespace {

std::string hex(const std::string &value) {
  static const char *digits = "0123456789abcdef";
  std::string out;
  out.reserve(value.size() * 2);
  for (const char raw : value) {
    const auto ch = static_cast<unsigned char>(raw);
    out.push_back(digits[ch >> 4]);
    out.push_back(digits[ch & 0x0F]);
  }
  return out;
}

void report(const std::string &name, const std::string &value) {
  std::cout << name << '\t' << hex(value) << '\n';
}

void absent(const std::string &name) { std::cout << name << "\t-\n"; }

void report(const std::string &name, const std::optional<std::string> &value) {
  if (value.has_value()) {
    report(name, *value);
  } else {
    absent(name);
  }
}

std::string number(double value) {
  std::ostringstream out;
  out.precision(10);
  out << value;
  return out.str();
}

std::string boolean(bool value) { return value ? "true" : "false"; }

} // namespace

int main(int argc, char **argv) {
  if (argc < 2) {
    std::cerr << "usage: plugin_probe <frame-type>\n";
    return 2;
  }
  const std::string kind = argv[1];
  std::ostringstream buffer;
  buffer << std::cin.rdbuf();
  const std::string frame = buffer.str();

  using zoal_atc::transport::json_bool_field;
  using zoal_atc::transport::json_string_field;
  using zoal_atc::transport::json_uint_field;

  if (kind == "atc_reply") {
    // The order parse_atc_reply asks in: the type first, and the reply is
    // dropped entirely when the text does not parse.
    report("type", json_string_field(frame, "type"));
    const auto text = json_string_field(frame, "text");
    report("text", text);
    report("parsed", boolean(text.has_value()));
    report("session_id", json_string_field(frame, "session_id"));
    report("category", json_string_field(frame, "category"));
    const auto speak = json_bool_field(frame, "speak");
    report("speak", speak.has_value() ? boolean(*speak) : std::string("-"));
    const auto generation = json_uint_field(frame, "generation");
    report("generation", generation.has_value() ? std::to_string(*generation)
                                                : std::string("-"));
    report("speaker", json_string_field(frame, "speaker"));
    report("heard_id", json_string_field(frame, "heard_id"));
    return 0;
  }
  if (kind == "stt_context") {
    // The prompt to transcribe with, and the language to transcribe in, read
    // the way the plugin's stt_context reader reads them.
    report("type", json_string_field(frame, "type"));
    report("language", json_string_field(frame, "language"));
    report("prompt", json_string_field(frame, "prompt"));
    return 0;
  }
  if (kind == "telemetry_control") {
    const auto control = zoal_atc::telemetry::parse_telemetry_control(frame);
    report("valid", boolean(control.valid));
    report("profile", control.profile);
    report("interval_secs", number(control.interval_secs));
    return 0;
  }
  if (kind == "telemetry_query") {
    const auto query = zoal_atc::telemetry::parse_telemetry_query(frame);
    report("valid", boolean(query.valid));
    report("query_id", std::to_string(query.query_id));
    report("datarefs", std::to_string(query.datarefs.size()));
    for (std::size_t index = 0; index < query.datarefs.size(); ++index) {
      report("dataref." + std::to_string(index), query.datarefs[index]);
    }
    return 0;
  }
  if (kind == "radio_tune") {
    const auto tune = zoal_atc::telemetry::parse_radio_tune_command(frame);
    report("valid", boolean(tune.valid));
    report("frequency_mhz", number(tune.frequency_mhz));
    report("com", std::to_string(tune.com));
    report("target", tune.target);
    return 0;
  }
  // The GUI frames go through a different reader in the client: one that walks
  // the object's top-level keys and steps over a nested value whole, rather
  // than the substring search every other frame above is subject to. That
  // difference is the whole reason these two cases exist here — a payload with
  // structure in it is either safe or it is not, and this is where that is
  // settled against the plugin instead of argued about.
  if (kind == "gui_response") {
    const auto response = zoal_atc::gui::parse_gui_response(frame);
    report("is_gui", boolean(zoal_atc::gui::is_gui_frame(frame)));
    report("parsed", boolean(response.has_value()));
    if (!response.has_value()) {
      return 0;
    }
    report("request_id", std::to_string(response->request_id));
    report("ok", boolean(response->ok));
    report("payload", response->payload_json);
    report("error", response->error);
    return 0;
  }
  if (kind == "gui_event") {
    const auto pushed = zoal_atc::gui::parse_gui_event(frame);
    report("is_gui", boolean(zoal_atc::gui::is_gui_frame(frame)));
    report("parsed", boolean(pushed.has_value()));
    if (!pushed.has_value()) {
      return 0;
    }
    report("event", pushed->event);
    report("payload", pushed->payload_json);
    return 0;
  }
  std::cerr << "plugin_probe: unknown frame type " << kind << "\n";
  return 2;
}
