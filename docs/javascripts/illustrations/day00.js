/* Day 0 illustrations: how to read a Go declaration. Each part of the line
 * gets a coloured bracket and a name: the keyword is grey, the thing being
 * declared blue, what goes in orange, what comes out green. */
(function () {
  "use strict";
  if (typeof window === "undefined") return;
  var I = window.Illo;

  var CW = 10.8;  // advance of one 18px monospace character
  var X0 = 36;    // left edge of the code line
  var CODE_Y = 64;

  // parts: [text, label, tone]; a part with no label is plain text.
  function decl(parts) {
    var body = "", x = X0, rows = [[], [], []];
    parts.forEach(function (p) {
      var w = p[0].length * CW;
      body += '<text class="illo-decl' + (p[1] ? " illo-decl__part illo-tone-" + (p[2] || "blue") : "") +
        '" x="' + x + '" y="' + CODE_Y + '" xml:space="preserve">' + I.esc(p[0]) + "</text>";
      if (p[1]) {
        var x1 = x + (p[0][0] === " " ? CW : 0) + 1, x2 = x + w - 1;
        body += '<path class="illo-decl__bracket illo-tone-' + (p[2] || "blue") + '" d="M' + x1 + " " + (CODE_Y + 8) +
          " v6 H" + x2 + " v-6" + '"/>';
        // Put the label in the first row where it doesn't collide.
        var mid = (x1 + x2) / 2, lw = p[1].length * 6.9 + 12;
        var row = 0;
        while (row < rows.length - 1 && rows[row].some(function (r) { return Math.abs(r.mid - mid) < (r.w + lw) / 2; })) row++;
        rows[row].push({ mid: mid, w: lw });
        var ly = CODE_Y + 36 + row * 22;
        if (row) body += '<line class="illo-decl__lead illo-tone-' + (p[2] || "blue") + '" x1="' + mid + '" y1="' + (CODE_Y + 15) + '" x2="' + mid + '" y2="' + (ly - 12) + '"/>';
        body += I.text(mid, ly, p[1], "illo-decl__label illo-tone-" + (p[2] || "blue"), "middle");
      }
      x += w;
    });
    return body;
  }

  function frame(parts, note, label) {
    var body = decl(parts);
    if (note) body += I.text(X0, 182, note, "illo-decl__note");
    return I.svg(720, 196, label, body, "illo__svg--scene");
  }

  // ---- decl-anatomy ------------------------------------------------------------

  var STEPS = [
    { say: "A function: the keyword func, the name, the parameters in parentheses, then the result type. Each parameter is name first, type second.",
      parts: [["func", "keyword", "muted"], [" Add", "name", "blue"], ["(a int, b int)", "parameters: name, then type", "orange"], [" int", "result type", "green"], [" {"]],
      note: "C++: int Add(int a, int b) {" },
    { say: "Neighbouring parameters with the same type can share it: a, b int means both are ints.",
      parts: [["func"], [" Add"], ["(a, b int)", "a and b are both int", "orange"], [" int"], [" {"]],
      note: "Same function, shorter parameter list." },
    { say: "Several results go in parentheses too. By convention an error comes last.",
      parts: [["func", "keyword", "muted"], [" Divide", "name", "blue"], ["(a, b int)", "parameters", "orange"], [" (int, error)", "two results", "green"], [" {"]],
      note: "Call it as q, err := Divide(7, 2)." },
    { say: "Results can have names. They start as zero values, and a bare return returns them.",
      parts: [["func"], [" Divide"], ["(a, b int)"], [" (q int, err error)", "named results", "green"], [" {"]],
      note: "Named results also document what each value means." },
    { say: "A receiver in parentheses before the name makes it a method. (l *Ledger) means: called on a *Ledger, known as l inside.",
      parts: [["func", "keyword", "muted"], [" (l *Ledger)", "receiver: the explicit this", "orange"], [" Post", "method name", "blue"], ["(e Entry)", "parameters", "orange"], [" error", "result", "green"], [" {"]],
      note: "C++: Error Ledger::Post(Entry e) {   called as ledger.Post(e)" },
    { say: "Type parameters go in square brackets between the name and the parameters. Here T can be any type.",
      parts: [["func", "keyword", "muted"], [" Map", "name", "blue"], ["[T any]", "type parameters", "orange"], ["(xs []T, f func(T) T)", "parameters", "orange"], [" []T", "result", "green"], [" {"]],
      note: "C++: template <typename T> std::vector<T> Map(std::span<T> xs, F f)" },
    { say: "A variable: var, the name, the type, then an optional value. Leave the value out and it starts at zero.",
      parts: [["var", "keyword", "muted"], [" count", "name", "blue"], [" int", "type", "orange"], [" = 3", "initial value (optional)", "green"]],
      note: "C++: int count = 3;" },
    { say: "Inside a function, := declares and assigns in one go, and the type comes from the value.",
      parts: [["count", "new variable", "blue"], [" :=", "declare and assign", "muted"], [" 3", "value; its type, int, is inferred", "green"]],
      note: "C++: auto count = 3;" },
    { say: "A type declaration: type, the new name, then what it's made of. Amount is a new type built on int64, with methods of its own.",
      parts: [["type", "keyword", "muted"], [" Amount", "new type name", "blue"], [" int64", "underlying type", "orange"]],
      note: "C++: a strong typedef, roughly enum class Amount : std::int64_t {};" },
    { say: "A struct type works the same way: type, name, then struct { fields }. Each field is name, then type.",
      parts: [["type", "keyword", "muted"], [" Account", "new type name", "blue"], [" struct {", "made of fields", "orange"], [" ID string;", "field: name, then type", "green"], [" Balance int64", "another field", "green"], [" }"]],
      note: "Written on one line here; gofmt puts one field per line." },
  ];

  function anatomy(el) {
    I.stepper(el, {
      steps: STEPS.map(function (s) {
        return { say: s.say, draw: function () { return frame(s.parts, s.note, s.say); } };
      }),
    });
  }

  // ---- read-type --------------------------------------------------------------

  var TYPE = [
    ["var m ", "m is", "blue"],
    ["map[string]", "a map from string", "orange"],
    ["[]", "to slices", "orange"],
    ["*", "of pointers", "orange"],
    ["Account", "to Account", "green"],
  ];

  function readType(el) {
    var steps = TYPE.map(function (_, upTo) {
      var parts = TYPE.map(function (p, i) { return i <= upTo ? [p[0], p[1], p[2]] : [p[0]]; });
      var words = TYPE.slice(0, upTo + 1).map(function (p) { return p[1]; }).join(" ");
      return {
        say: upTo < TYPE.length - 1 ? "Read left to right: " + words + "..." : "Read left to right: " + words + ". No spiral rule, no parentheses.",
        draw: function () {
          var note = upTo === TYPE.length - 1 ? "C++: std::unordered_map<std::string, std::vector<Account*>> m;" : "";
          return frame(parts, note, words);
        },
      };
    });
    I.stepper(el, { steps: steps });
  }

  I.register("decl-anatomy", anatomy);
  I.register("read-type", readType);
})();
