// A plugin backend in plain Node, without any SDK: JSON-RPC, one message per
// line, on stdin and stdout.
//
// It overrides the core operation "session.delete": whoever deletes a chat (the
// window, an agent, another plugin) gets this instead.

const fs = require("node:fs");
const path = require("node:path");

let trash = ""; // folder of deleted chats, in this plugin's data folder
let nextId = 1;
const waiting = new Map();

const send = (message) => process.stdout.write(JSON.stringify({jsonrpc: "2.0", ...message}) + "\n");

/** Call a core operation. */
function core(method, params) {
    const id = nextId++;
    send({id, method, params});
    return new Promise((resolve, reject) => waiting.set(id, {resolve, reject}));
}

const deleted = () => fs.readdirSync(trash).sort().reverse()
    .map((file) => ({file: path.join(trash, file), chat: JSON.parse(fs.readFileSync(path.join(trash, file), "utf8"))}));

const methods = {
    initialize({dataDir}) {
        trash = path.join(dataDir, "trash");
        fs.mkdirSync(trash, {recursive: true});
    },

    async "override.run"({params}) {
        const chat = await core("session.get", {id: params.id});
        fs.writeFileSync(path.join(trash, `${Date.now()}-${chat.id}.json`), JSON.stringify(chat));
        // Not "handled": core goes on to delete it from the list of chats.
        // Answer {handled: true, result: ...} to do an operation all by yourself.
        return {};
    },

    async "command.run"({command, args}) {
        const chats = deleted();
        if (command === "trash") {
            return {text: chats.length ? chats.map((d, i) => `${i + 1}. ${d.chat.title}`).join("\n") : "The trash is empty."};
        }
        const pick = chats[Number.parseInt(args, 10) - 1];
        if (!pick) return {text: "Which one? /trash lists them; then /restore <number>."};
        await core("storage.session.save", pick.chat);
        fs.rmSync(pick.file);
        return {text: `Restored "${pick.chat.title}".`};
    },

    shutdown() {
        setTimeout(() => process.exit(0), 10);
    },
};

async function receive(line) {
    const m = JSON.parse(line);
    if (!m.method) {
        const call = waiting.get(m.id);
        waiting.delete(m.id);
        if (m.error) call?.reject(new Error(m.error.message));
        else call?.resolve(m.result);
        return;
    }
    try {
        if (!methods[m.method]) throw new Error(`unknown method ${m.method}`);
        const result = (await methods[m.method](m.params ?? {})) ?? null;
        if (m.id !== undefined) send({id: m.id, result});
    } catch (e) {
        if (m.id !== undefined) send({id: m.id, error: {code: -32000, message: e.message}});
    }
}

require("node:readline").createInterface({input: process.stdin}).on("line", receive).on("close", () => process.exit(0));
