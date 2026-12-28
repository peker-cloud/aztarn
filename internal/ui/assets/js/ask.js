// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

/** ask reads values from the server. passive does not count as use of the
 *  session. */
export async function ask(address, passive) {
  const answer = await fetch(address, { headers: passive ? { "Aztarn-Passive": "1" } : {} });
  if (answer.status === 401) {
    location.reload(); // the server answers with the sign-in screen
    await new Promise(() => {});
  }
  if (!answer.ok) {
    const text = await answer.text();
    let said = text;
    try {
      const { error } = JSON.parse(text);
      said = `${error.code}: ${error.message}`;
    } catch {
      // A line of text.
    }
    throw new Error(said);
  }
  return answer.json();
}
