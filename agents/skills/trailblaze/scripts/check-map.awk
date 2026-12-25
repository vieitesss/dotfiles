# Report the lines of a map body that draw-map can't place. Exits 1 if any.
function bad(msg) { print "line " NR ": " msg; failed = 1 }
function name_in(s) { sub(/^[^*]*\*\*/, "", s); sub(/\*\*.*$/, "", s); return s }
function uses(name) { refs++; ref_line[refs] = NR; ref_name[refs] = name }
# A build says which elements it touches, so the drawing can show it as a slice.
function end_item() { if (build) { print "line " build ": a build needs a \"- touches: **<element>**\" line"; failed = 1 } build = 0 }
{ sub(/\r$/, "") }
/^## / { end_item(); part = substr($0, 4); sub(/ +$/, "", part); seen[part] = 1; next }
/^[ \t]*$/ { next }
part == "Elements" {
  if ($0 ~ /^- (⚫|🟢|🔵|🟡|⚪) *\*\*[^*]+\*\*/) {
    n = name_in($0)
    if (n in element) bad("element \"" n "\" is listed twice")
    element[n] = 1
    # Words in brackets right after the name: a kind, "changes", or both.
    t = $0; sub(/^[^*]*\*\*[^*]+\*\* */, "", t)
    kinds = 0
    if (t ~ /^\([a-z, ]+\) *(:|→|$)/) {
      sub(/^\(/, "", t); sub(/\).*$/, "", t)
      count = split(t, tag, /, */)
      for (i = 1; i <= count; i++) {
        if (tag[i] ~ /^(screen|worker|store|system)$/) { kinds++; kind[n] = tag[i] }
        else if (tag[i] != "changes") bad("unknown kind \"" tag[i] "\"")
      }
    }
    if (kinds > 1) bad("element \"" n "\" has more than one kind")
    if (!kinds && $0 !~ /^- ⚪/) bad("element \"" n "\" needs a kind: screen, worker, store or system")
  } else if ($0 ~ /^[ \t]+- 🟡 *[^ ]/) {
  } else if ($0 ~ /^[ \t]+- .+ → \*\*[^*]+\*\*/) {
    t = $0; sub(/^.* → /, "", t); t = name_in(t); uses(t)
    if ($0 ~ /^[ \t]+- part of → /) {
      if (n in owner) bad("element \"" n "\" is part of two others")
      owner[n] = t; owner_line[n] = NR
    }
  } else bad("not an element, relation or question: " $0)
}
part == "Decisions" {
  if ($0 ~ /^- \*\*[^*]+\*\*/) uses(name_in($0))
  else bad("a decision starts with - **<element>**: " $0)
}
part == "Next" || part == "Done" {
  if ($0 ~ /^- /) { end_item(); if (part == "Next" && $0 ~ /: build([^a-z]|$)/) build = NR }
  else if ($0 ~ /^[ \t]+- touches: /) {
    build = 0
    count = split($0, piece, /\*\*/)
    if (count < 3) bad("touches names no element")
    for (i = 2; i < count; i += 2) uses(piece[i])
  }
}
END {
  end_item()
  for (i = 1; i <= refs; i++) if (!(ref_name[i] in element)) {
    print "line " ref_line[i] ": no element is named \"" ref_name[i] "\""; failed = 1
  }
  for (n in owner) {
    if ((owner[n] in element) && kind[n] != kind[owner[n]]) {
      print "line " owner_line[n] ": a part has the same kind as its owner; use another relation"; failed = 1
    }
    t = owner[n]
    for (i = 0; i < NR && (t in owner) && t != n; i++) t = owner[t]
    if (t == n) { print "line " owner_line[n] ": \"" n "\" ends up inside itself"; failed = 1 }
  }
  split("Destination,Elements,Decisions,Next", want, ",")
  for (i = 1; i <= 4; i++) if (!(want[i] in seen)) { print "missing section: ## " want[i]; failed = 1 }
  exit failed
}
