-- +goose Up
-- +goose StatementBegin
create function aviary_add_usage(session uuid, total bigint, input bigint, output bigint,
                                 thought bigint, cached_read bigint, cached_write bigint) returns void language sql as $$
    update sessions set total_tokens = total_tokens + total,
           input_tokens = input_tokens + coalesce(input, 0),
           output_tokens = output_tokens + coalesce(output, 0),
           thought_tokens = coalesce(thought_tokens + thought, thought_tokens, thought),
           cached_read_tokens = coalesce(cached_read_tokens + cached_read, cached_read_tokens, cached_read),
           cached_write_tokens = coalesce(cached_write_tokens + cached_write, cached_write_tokens, cached_write)
    where id = session
$$;
-- +goose StatementEnd

-- Count usage on the transition to a terminal state.
-- +goose StatementBegin
create function aviary_add_turn_usage() returns trigger language plpgsql as $$
begin
    perform aviary_add_usage(new.session_id, new.total_tokens, new.input_tokens, new.output_tokens,
                             new.thought_tokens, new.cached_read_tokens, new.cached_write_tokens);
    return null;
end
$$;
-- +goose StatementEnd

create trigger turns_usage after update of ended_at on turns
    for each row when (old.ended_at is null and new.ended_at is not null and new.total_tokens is not null)
    execute function aviary_add_turn_usage();

-- +goose Down
drop trigger turns_usage on turns;
drop function aviary_add_turn_usage();
drop function aviary_add_usage(uuid, bigint, bigint, bigint, bigint, bigint, bigint);
