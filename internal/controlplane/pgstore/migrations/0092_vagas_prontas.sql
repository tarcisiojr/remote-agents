-- As vagas prontas do Kubernetes (ADR 0070): um lugar num nó e os discos novos de uma sandbox
-- que ainda não existe. id é o que ela terá.
CREATE TABLE ready_slots (
    id         text PRIMARY KEY,
    state      text NOT NULL CHECK (state IN ('preparing', 'ready', 'away', 'taken', 'dropping')),
    -- node é o nó em que os discos estão conectados; vazio até ela ficar pronta.
    node       text NOT NULL DEFAULT '',
    -- config resume as imagens, os recursos e os discos com que ela nasceu.
    config     text NOT NULL,
    created_at timestamptz NOT NULL,
    ready_at   timestamptz,
    taken_at   timestamptz
);
