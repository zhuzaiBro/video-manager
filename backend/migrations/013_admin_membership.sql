-- The restored platform database uses Supabase login and omits the local
-- password functions from 004. Install just the authenticated membership RPC.
BEGIN;
SET LOCAL lock_timeout = '4s';
CREATE SCHEMA IF NOT EXISTS platform;

CREATE OR REPLACE FUNCTION platform.admin_apply_membership(
    p_user uuid, p_level integer, p_consultation bigint
) RETURNS jsonb
LANGUAGE plpgsql SECURITY DEFINER SET search_path = ''
AS $$
DECLARE
    profile jsonb;
    username_base text;
    new_username text;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM public.user_profiles WHERE id = auth.uid() AND is_admin IS TRUE
    ) THEN
        RAISE EXCEPTION 'admin required' USING ERRCODE = '42501';
    END IF;
    IF p_level IS NULL OR p_level NOT BETWEEN 0 AND 5 OR p_consultation IS NULL
       OR p_consultation < 0 OR (p_consultation > 0 AND p_level = 0) THEN
        RAISE EXCEPTION 'invalid membership change' USING ERRCODE = '22023';
    END IF;

    -- A new Supabase user can already have a profile without a local auth row.
    -- Only consult the local auth mirror when a profile needs to be created.
    IF NOT EXISTS (SELECT 1 FROM public.user_profiles WHERE id = p_user) THEN
        SELECT regexp_replace(lower(split_part(email, '@', 1)), '[^a-z0-9_]', '', 'g')
        INTO username_base FROM auth.users WHERE id = p_user;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'user not found' USING ERRCODE = 'P0002';
        END IF;
        new_username := CASE WHEN coalesce(username_base, '') = ''
            THEN 'user_' || left(replace(p_user::text, '-', ''), 27)
            ELSE left(username_base, 24) || '_' || left(p_user::text, 8)
        END;
        INSERT INTO public.user_profiles (id, username, display_name, avatar_url, is_admin)
        VALUES (p_user, new_username, new_username,
                'https://api.dicebear.com/7.x/identicon/svg?seed=' || p_user::text, false)
        ON CONFLICT (id) DO NOTHING;
    END IF;

    UPDATE public.user_profiles AS p
    SET vip_level = p_level, vip_expires_at = NULL
    WHERE p.id = p_user
    RETURNING to_jsonb(p) INTO STRICT profile;

    IF p_consultation > 0 THEN
        UPDATE public.membership_consultation_requests
        SET status = 'paid', paid_at = now()
        WHERE id = p_consultation AND user_id = p_user AND status <> 'paid';
        IF NOT FOUND THEN
            -- Raising rolls back the profile change as well, including stale retries.
            RAISE EXCEPTION 'consultation unavailable' USING ERRCODE = 'ZC001';
        END IF;
    END IF;
    RETURN profile;
END;
$$;

REVOKE ALL ON FUNCTION platform.admin_apply_membership(uuid, integer, bigint) FROM PUBLIC;
GRANT USAGE ON SCHEMA platform TO authenticated;
GRANT EXECUTE ON FUNCTION platform.admin_apply_membership(uuid, integer, bigint) TO authenticated;
COMMIT;
