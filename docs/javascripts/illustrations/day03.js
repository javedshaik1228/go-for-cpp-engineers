/* Day 3 illustrations: an interface value is a tag with two pockets, one
 * for "what type is this" and one for "where is the value". */
(function () {
  "use strict";
  if (typeof window === "undefined") return;
  var I = window.Illo;

  // A two-pocket interface tag. tab/data: label text, or null for an empty pocket.
  function ifaceTag(x, y, name, tab, data, tone) {
    var w = 120;
    var out = '<g class="illo-tone-' + (tone || "blue") + '">' +
      '<rect class="illo-tag" x="' + x + '" y="' + y + '" width="' + (2 * w + 24) + '" height="86" rx="10"/>' +
      '<circle class="illo-tag-hole" cx="' + (x + 12) + '" cy="' + (y + 43) + '" r="4"/>' +
      I.text(x + 24, y + 20, name, "illo-tag-name") + "</g>";
    out += I.box(x + 24, y + 30, w - 6, 46, { tone: tab ? "blue" : "muted", text: tab ? "tab" : "tab: nil", sub: tab ? "→ type info" : "empty", dashed: !tab, mono: true });
    out += I.box(x + 24 + w, y + 30, w - 6, 46, { tone: data ? "green" : "muted", text: data ? "data" : "data: nil", sub: data || "empty", dashed: data == null, mono: true });
    return out;
  }

  // ---- iface: s := ledger.NewMemStore() ------------------------------------

  function iface(el) {
    var body = ifaceTag(30, 20, "var s ledger.Store", true, "→ the value", "blue");
    body += I.arrow(111, 96, 111, 150, "illo-tone-blue");
    body += I.box(30, 152, 330, 108, { tone: "blue", rx: 10 });
    body += I.text(46, 176, "itab: one per (interface, concrete type) pair", "illo-small");
    body += I.text(46, 198, "inter  ledger.Store", "illo-box__text illo-mono");
    body += I.text(46, 218, "_type  *ledger.MemStore", "illo-box__text illo-mono");
    body += I.text(46, 238, "fun    Account, Balance, CreateAccount, …", "illo-box__text illo-mono");
    body += I.arrow(231, 76, 430, 76, "illo-tone-green");
    body += I.box(432, 40, 250, 72, { tone: "green", text: "MemStore{…}", sub: "the data word is the *MemStore", mono: true });
    body += I.text(432, 152, "No hidden vptr inside MemStore.", "illo-small");
    body += I.text(432, 170, "Type info travels with the interface", "illo-small");
    body += I.text(432, 188, "value, not with the object.", "illo-small");
    body += I.text(432, 222, "any is the same with no methods:", "illo-small");
    body += I.text(432, 240, "(type, data)", "illo-small illo-mono");
    I.figure(el, I.svg(720, 276, "An interface value is two words: tab points to an itab with the interface, the concrete type and method pointers; data points to the MemStore.", body, "illo__svg--scene"),
      "An interface value is a two-pocket tag: 16 bytes. The <b>tab</b> pocket points at the itab, Go's vtable, built once per (interface, type) pair. The <b>data</b> pocket points at the value.");
  }

  // ---- typed-nil: a nil pointer inside an error ----------------------------

  var CODE = [
    "var err *TransitionError    // a pointer: one word, nil",
    "return err                  // converted to error",
    "err != nil                  // true",
    "fmt.Println(err)            // prints <nil>",
    "return nil                  // the fix",
  ];

  function typedNil(el) {
    function s(body, label) { return I.svg(720, 220, label, body, "illo__svg--scene"); }
    I.stepper(el, {
      code: CODE,
      steps: [
        { line: 0, say: "A *TransitionError is a plain pointer, one word. Nothing went wrong, so it stays nil.",
          draw: function () {
            return s(I.box(60, 60, 200, 70, { tone: "muted", text: "nil", sub: "err *TransitionError", dashed: true, mono: true }) +
              I.text(300, 100, "one word, no type information inside", "illo-small"), "A nil pointer");
          } },
        { line: 1, say: "Returning it as an error fills both pockets: tab gets the (error, *TransitionError) type info, data gets the nil pointer.",
          draw: function () {
            return s(ifaceTag(40, 30, "the returned error", true, "nil pointer", "orange") +
              I.arrow(121, 106, 121, 150, "illo-tone-blue") +
              I.box(40, 152, 240, 50, { tone: "blue", text: "itab (error, *TransitionError)", mono: true }) +
              I.text(360, 70, "The type pocket is full.", "illo-small") +
              I.text(360, 90, "Only the data pocket holds nil.", "illo-small"), "The error interface holds a type and a nil pointer");
          } },
        { line: 2, say: "An interface is nil only when both pockets are empty. This one has a type, so err != nil, and every caller takes the error path.",
          draw: function () {
            return s(ifaceTag(30, 40, "returned error", true, "nil pointer", "orange") +
              I.text(328, 90, "≠", "illo-big", "middle") +
              ifaceTag(370, 40, "nil error", false, null, "muted") +
              I.cross(355, 160), "The returned error is not equal to a nil error");
          } },
        { line: 3, say: "Printing makes it worse: Error() dereferences the nil pointer, fmt recovers the panic and prints <nil>. The log says there's no error.",
          draw: function () {
            return s(ifaceTag(30, 40, "returned error", true, "nil pointer", "orange") +
              I.laptop(400, 46, 240, [{ t: "$ payd" }, { t: "transition failed: <nil>", tone: "red" }, { t: "(but err != nil was true)" }]), "The log line says nil");
          } },
        { line: 4, say: "return nil literally on success. Both pockets stay empty, so err == nil works.",
          draw: function () {
            return s(ifaceTag(30, 40, "returned error", false, null, "green") + I.check(330, 83) +
              I.text(360, 88, "both pockets empty: a nil interface", "illo-small"), "Returning nil leaves both pockets empty");
          } },
      ],
    });
  }

  I.register("iface", iface);
  I.register("typed-nil", typedNil);
})();
