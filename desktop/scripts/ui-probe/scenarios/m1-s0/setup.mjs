// The fixture projects are trusted from the start: Core 1.7 refuses terminal.start in an untrusted workspace
// (DT-08: the app reaches Core only through the daemon's Host API), and these steps open the terminal panel.
export default async function setup() {
  return { trustProjects: true };
}
