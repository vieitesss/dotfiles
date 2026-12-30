-- recado for Rex: two actions, "recado_tui" and "recado_agents".
--
-- Load it from init.lua and bind the actions to keys (see README.md):
--   local recado = dofile("/path/to/recado/rex/recado.lua")
--   recado.bin = "/path/to/recado" -- only when recado isn't found
local M = {}

local terminal = "com.superlogical.terminal"
local home = os.getenv("HOME") or ""
local read_timeout = 3 -- seconds for each machine
-- The TUI covers the panes behind it, which a floating layer otherwise shows.
local theme = { background = "#0d1117", foreground = "#e6edf3", scheme = "dark" }

local not_found = "recado not found: set the bin field of rex/recado.lua in init.lua to its path"

local function fail(message)
    error("recado: " .. message, 0)
end

-- Where recado may be, the server's PATH often lacking it. A configured path is
-- the only one tried, so a wrong one is reported.
local function candidates(configured)
    if configured then return { configured } end
    return { "recado", home .. "/.local/bin/recado", home .. "/go/bin/recado",
        "/opt/homebrew/bin/recado", "/usr/local/bin/recado" }
end

-- text on one line, without control characters.
local function clean(text)
    text = tostring(text or ""):gsub("\27%[[0-?]*[ -/]*[@-~]", "")
    text = text:gsub("\194[\128-\159]", ""):gsub("%c", " "):gsub("%s+", " ")
    return (text:gsub("^ ", ""):gsub(" $", ""))
end

-- Why a command failed, from its result.
local function why(result)
    if result.timed_out then return "no answer in " .. read_timeout .. " s" end
    local text = clean(result.stderr):gsub("^Error: ", "")
    if text == "" then return "exit status " .. result.code end
    return text
end

local function start(argv)
    return rex.exec.start(argv, { timeout = read_timeout })
end

-- The JSON a finished recado command printed, or nil and why there is none.
local function answer(handle, field)
    local result = handle:wait()
    if not result.ok then return nil, why(result) end
    local ok, doc = pcall(rex.json.decode, result.stdout)
    if not ok or type(doc) ~= "table" then return nil, "cannot read its answer" end
    return type(doc[field]) == "table" and doc[field] or {}
end

-- The path of recado and the configured machines' names.
local function machines()
    local bin, handle
    for _, path in ipairs(candidates(M.bin)) do
        handle = start({ path, "machine", "ls", "--json" })
        if handle then
            bin = path
            break
        end
    end
    if not bin then fail(not_found) end
    local list, problem = answer(handle, "machines")
    if not list then fail("cannot list machines: " .. problem) end
    local names = {}
    for _, machine in ipairs(list) do table.insert(names, machine.name) end
    return bin, names
end

-- The fields the plugin reads of a listed agent, and their types.
local agent_fields = {
    id = "string", name = "string", cwd = "string", state = "string", live = "boolean",
    launched_by = "string", rex_block = "string", rex_session = "string",
}

local function well_formed(agent)
    if type(agent) ~= "table" or (agent.id or "") == "" then return false end
    for field, kind in pairs(agent_fields) do
        if agent[field] ~= nil and type(agent[field]) ~= kind then return false end
    end
    return true
end

-- Every machine's live agents, read side by side: the listings, and the
-- machines left out with the reason.
local function read(bin, names)
    -- --all: a gone Subagent still links a busy one to the agent above it.
    local reads = { { machine = "local", handle = start({ bin, "agents", "--json", "--all" }) } }
    for _, name in ipairs(names) do
        table.insert(reads, { machine = name, handle = start({ bin, "agents", "--machine", name, "--json", "--all" }) })
    end
    local listings, skipped = {}, {}
    for _, one in ipairs(reads) do
        local list, problem
        if one.handle then list, problem = answer(one.handle, "agents") end
        if list then
            local agents = {}
            for _, agent in ipairs(list) do
                if well_formed(agent) then table.insert(agents, agent) end
            end
            table.insert(listings, { machine = one.machine, agents = agents })
        else
            table.insert(skipped, { machine = one.machine, problem = problem or "cannot run recado" })
        end
    end
    return listings, skipped
end

-- The "machine/id" of the agent that launched one listed by machine, or nil.
local function creator(launched_by, machine, local_ids)
    local upstream = launched_by:match("^recado%+upstream://[^/]+/(.+)$")
    if upstream then
        -- Another machine names an agent here by this installation's id.
        if machine ~= "local" and local_ids[upstream] then return "local/" .. upstream end
        return nil
    end
    local on, id = launched_by:match("^recado://([^/]+)/(.+)$")
    if on == nil then return nil end
    if on == "local" then return machine .. "/" .. id end
    if machine == "local" then return on .. "/" .. id end
end

-- Sets waiting on every listed agent. This is the rule of Waiting in
-- internal/tui/rows.go; a contract test holds the two to the same answers.
local function mark_waiting(listings)
    local agents, local_ids, parent = {}, {}, {}
    for _, listing in ipairs(listings) do
        for _, agent in ipairs(listing.agents) do
            agent.machine = listing.machine
            agents[listing.machine .. "/" .. agent.id] = agent
            if listing.machine == "local" then local_ids[agent.id] = true end
        end
    end
    for key, agent in pairs(agents) do
        parent[key] = creator(agent.launched_by or "", agent.machine, local_ids)
    end

    local busy_below = {}
    for key, agent in pairs(agents) do
        if agent.state == "busy" or agent.state == "asking" then
            -- Stops at a marked creator, so a ring of creators ends.
            local up = parent[key]
            while up and not busy_below[up] do
                busy_below[up] = true
                up = parent[up]
            end
        end
    end
    for key, agent in pairs(agents) do
        local subagent = (agent.launched_by or "") ~= ""
        agent.waiting = agent.live and (agent.state == "asking" or
            (not subagent and agent.state == "idle" and not busy_below[key])) or false
    end
end

local function directory(agent)
    local cwd = clean(agent.cwd)
    if agent.machine == "local" and home ~= "" and (cwd == home or cwd:sub(1, #home + 1) == home .. "/") then
        cwd = "~" .. cwd:sub(#home + 1)
    end
    return cwd
end

-- The agents that have a Rex block: those waiting first, then by machine, in
-- the order read.
local function shown(listings)
    local list = {}
    for order, listing in ipairs(listings) do
        for _, agent in ipairs(listing.agents) do
            if agent.live and (agent.rex_block or "") ~= "" then
                local name = clean(agent.name)
                if name == "" then name = directory(agent):match("([^/]+)/*$") or clean(agent.id) end
                agent.title, agent.order = name, order
                table.insert(list, agent)
            end
        end
    end
    table.sort(list, function(a, b)
        if a.waiting ~= b.waiting then return a.waiting end
        if a.order ~= b.order then return a.order < b.order end
        if a.title ~= b.title then return a.title < b.title end
        return a.id < b.id
    end)
    return list
end

-- The environment for recado focus, which runs rex: the server's PATH may lack
-- it, and the caller's session and block are not its own.
local function focus_env(ctx)
    local bin = os.getenv("REX_BIN_DIR")
    local path = os.getenv("PATH") or "/usr/bin:/bin"
    return {
        PATH = bin and (bin .. ":" .. path) or path,
        REX_SESSION = false,
        REX_BLOCK = false,
        -- A client ID is only good on the server that gave it.
        REX_CLIENT = ctx.server == nil and ctx.client_id or false,
    }
end

local function focus_here(ctx, bin, agent)
    local result, problem = rex.exec({ bin, "focus", agent.id }, { env = focus_env(ctx), timeout = 25 })
    if not result then fail("cannot run recado focus: " .. tostring(problem)) end
    if not result.ok then fail(clean(result.stderr):gsub("^Error: ", "")) end
end

-- The Rex server of the host called name, or nil.
local function host(ctx, name)
    if ctx.server == name then return rex end
    for _, label in ipairs(rex.servers()) do
        if label == name then return rex.server(name) end
    end
end

-- The label of the app that ran the action, or nil. rex.call reaches the server
-- the action ran on, which is the one ctx.client_id is good on.
local function caller_label(ctx)
    for _, client in ipairs((rex.call("client.list") or {}).clients or {}) do
        local info = client.info
        if client.client_id == ctx.client_id and info and info.kind == "app" and info.label ~= "" then
            return info.label
        end
    end
end

-- The ID, on the host api, of the app that ran the action. Another person's app
-- may be connected there, so one not known to be the caller's is never used.
local function app_on(ctx, api, name)
    local reply, problem = api.call("client.list")
    if not reply then fail("cannot reach the Rex host " .. name .. ": " .. tostring(problem)) end
    local apps = {}
    for _, client in ipairs(reply.clients or {}) do
        if client.info and client.info.kind == "app" then table.insert(apps, client) end
    end
    if ctx.server == name then
        for _, app in ipairs(apps) do
            if app.client_id == ctx.client_id then return app.client_id end
        end
    end
    -- Each server gives the app an ID of its own; the label is the same.
    local label, same = caller_label(ctx), {}
    for _, app in ipairs(apps) do
        if label and app.info.label == label then table.insert(same, app.client_id) end
    end
    if #same == 0 then fail("connect the Rex app to the host " .. name) end
    if #same > 1 then
        fail("several Rex apps are connected to the host " .. name .. "; cannot tell which is yours")
    end
    return same[1]
end

-- The session and window holding the agent's block, which may have moved since
-- the agent started.
local function block_on(api, agent)
    local listed, problem = api.call("session.list")
    if not listed then fail("cannot reach the Rex host " .. agent.machine .. ": " .. tostring(problem)) end
    local ids = { agent.rex_session }
    for _, session in ipairs(listed.sessions or {}) do table.insert(ids, session.session_id) end
    for _, id in ipairs(ids) do
        -- A session's blocks are only described to a connection attached to it.
        if api.call("session.attach", { session_id = id }) then
            local found = api.call("session.describe_block", { session_id = id, block_id = agent.rex_block })
            if found then return id, found.block.window_id end
        end
    end
    fail(agent.title .. "'s Rex block no longer exists on " .. agent.machine)
end

-- What recado focus does, on the host named as the agent's machine.
local function focus_there(ctx, agent)
    local name = agent.machine
    local api = host(ctx, name)
    if not api then fail("add a Rex host named " .. name .. " to jump to its agents") end
    local app = app_on(ctx, api, name)
    local session, window = block_on(api, agent)
    local done, problem = api.call("client.perform", {
        client_id = app, action = "session.select", origin = "key",
        args = { session_id = session, window_id = window },
    })
    if not done then fail("the Rex app refused: " .. tostring(problem)) end
    done, problem = api.call("session.focus_block", { session_id = session, block_id = agent.rex_block })
    if not done then fail("cannot focus the block: " .. tostring(problem)) end
end

rex.action {
    name = "recado_agents",
    title = "Recado: Go to Agent",
    run = function(ctx)
        local bin, names = machines()
        local listings, skipped = read(bin, names)
        mark_waiting(listings)

        local items, by_id = {}, {}
        for _, agent in ipairs(shown(listings)) do
            local id = agent.machine .. "/" .. agent.id
            local state = agent.waiting and "WAITING" or clean(agent.state)
            if state == "" then state = "-" end
            local dir = directory(agent)
            by_id[id] = agent
            table.insert(items, {
                id = id, title = agent.title, detail = agent.machine, icon = "terminal",
                subtitle = dir == "" and state or (state .. " · " .. dir),
            })
        end
        if #items == 0 then
            table.insert(items, { id = "none", title = "No live agents with a Rex block" })
        end
        for _, one in ipairs(skipped) do
            table.insert(items, {
                id = "skipped " .. one.machine, title = one.machine .. " left out",
                subtitle = one.problem, icon = "server",
            })
        end

        -- A prompt can't be asked from inside pcall.
        local chosen, reason, detail = rex.ui.pick {
            title = "Go to agent",
            placeholder = "Filter agents",
            items = items,
        }
        if chosen == nil then
            if reason == "cancelled" then return end
            fail("no picker: " .. reason .. (detail and ": " .. detail or ""))
        end
        local agent = by_id[chosen]
        if not agent then return end
        if agent.machine == "local" then
            focus_here(ctx, bin, agent)
        else
            focus_there(ctx, agent)
        end
    end,
}

-- Runs in the floating terminal, after the shell's startup files, so PATH is
-- the user's own.
local tui_script = [[
for bin; do
  command -v "$bin" >/dev/null 2>&1 && exec "$bin" tui
done
printf '%s\nPress Enter to close.\n' "$0"
read -r _
]]

rex.action {
    name = "recado_tui",
    title = "Recado: Open TUI",
    run = function(ctx)
        local window_id
        if ctx.block_id then
            local found = rex.session.describe_block { block_id = ctx.block_id }
            window_id = found and found.block.window_id
        end
        local command = { "/bin/sh", "-c", tui_script, not_found }
        -- The configured path is one on this machine, not on the session's host.
        local configured = ctx.server == nil and M.bin or nil
        for _, path in ipairs(candidates(configured)) do table.insert(command, path) end
        local layer, problem = rex.session.new_layer {
            window_id = window_id,
            bounds = { 0.1, 0.1, 0.8, 0.8 },
            focus = true,
            layout = rex.layout.block {
                flavor = terminal .. ".shell",
                options = { command = command, interactive = true, theme = theme },
            },
        }
        if not layer then fail("cannot open the TUI: " .. tostring(problem)) end
    end,
}

return M
